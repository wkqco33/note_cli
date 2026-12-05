// Package local은 로컬 SQLite 기반 노트 저장소를 제공한다.
package local

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"time"

	"note_cli/api"
	"note_cli/embedding"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS notes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    title TEXT NOT NULL,
    content TEXT NOT NULL,
    category TEXT NOT NULL,
    images TEXT NOT NULL DEFAULT '[]',
    is_private INTEGER NOT NULL DEFAULT 0,
    pin_hash TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS files (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    filename TEXT NOT NULL,
    original_filename TEXT NOT NULL,
    file_size INTEGER NOT NULL,
    content_type TEXT NOT NULL,
    local_path TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS note_embeddings (
    note_id INTEGER PRIMARY KEY,
    model TEXT NOT NULL,
    dimensions INTEGER NOT NULL,
    vector BLOB NOT NULL,
    content_hash TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
`

// Store 로컬 노트 데이터베이스.
type Store struct {
	db       *sql.DB
	filesDir string
}

// Open 지정된 경로의 SQLite 데이터베이스를 열고 스키마를 초기화한다.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("로컬 데이터베이스를 열지 못했습니다: %w", err)
	}

	filesDir := filepath.Join(filepath.Dir(path), "files")
	if err := os.MkdirAll(filesDir, 0700); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("로컬 첨부파일 디렉토리를 생성하지 못했습니다: %w", err)
	}
	store := &Store{db: db, filesDir: filesDir}
	if err := store.initialize(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) initialize() error {
	statements := []string{
		"PRAGMA foreign_keys = ON",
		"PRAGMA journal_mode = WAL",
		"PRAGMA busy_timeout = 5000",
		schema,
	}
	for _, statement := range statements {
		if _, err := s.db.Exec(statement); err != nil {
			return fmt.Errorf("로컬 데이터베이스를 초기화하지 못했습니다: %w", err)
		}
	}
	return s.migrateSchema()
}

func (s *Store) migrateSchema() error {
	rows, err := s.db.Query("PRAGMA table_info(notes)")
	if err != nil {
		return fmt.Errorf("로컬 스키마 정보를 조회하지 못했습니다: %w", err)
	}
	defer func() { _ = rows.Close() }()

	cols := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return fmt.Errorf("로컬 스키마 컬럼을 읽지 못했습니다: %w", err)
		}
		cols[name] = true
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("로컬 스키마 정보를 읽지 못했습니다: %w", err)
	}

	if !cols["is_private"] {
		if _, err := s.db.Exec("ALTER TABLE notes ADD COLUMN is_private INTEGER NOT NULL DEFAULT 0"); err != nil {
			return fmt.Errorf("is_private 컬럼을 추가하지 못했습니다: %w", err)
		}
	}
	if !cols["pin_hash"] {
		if _, err := s.db.Exec("ALTER TABLE notes ADD COLUMN pin_hash TEXT"); err != nil {
			return fmt.Errorf("pin_hash 컬럼을 추가하지 못했습니다: %w", err)
		}
	}
	return nil
}

// Close 데이터베이스 연결을 닫는다.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// GetBoards 현재 저장된 모든 노트를 수정 시간 역순으로 반환한다.
func (s *Store) GetBoards() ([]api.BoardRead, error) {
	rows, err := s.db.Query(`
		SELECT id, title, content, category, images, is_private, pin_hash, created_at, updated_at
		FROM notes ORDER BY updated_at DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("로컬 노트 목록을 조회하지 못했습니다: %w", err)
	}
	defer func() { _ = rows.Close() }()

	boards := make([]api.BoardRead, 0)
	for rows.Next() {
		raw, err := scanBoard(rows)
		if err != nil {
			return nil, err
		}
		boards = append(boards, maskBoardIfPrivate(raw.BoardRead))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("로컬 노트 목록을 읽지 못했습니다: %w", err)
	}
	return boards, nil
}

// CreateBoard 새 노트를 저장한다.
func (s *Store) CreateBoard(board api.BoardCreate) (*api.BoardRead, error) {
	var pinHash sql.NullString
	isPrivateInt := 0
	if board.IsPrivate {
		hashed, err := hashPin(board.Pin)
		if err != nil {
			return nil, err
		}
		pinHash = sql.NullString{String: hashed, Valid: true}
		isPrivateInt = 1
	} else if board.Pin != "" {
		return nil, fmt.Errorf("일반 노트에는 비밀번호를 설정할 수 없습니다")
	}

	images, err := json.Marshal(board.Images)
	if err != nil {
		return nil, fmt.Errorf("첨부파일 목록을 직렬화하지 못했습니다: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := s.db.Exec(`
		INSERT INTO notes (title, content, category, images, is_private, pin_hash, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		board.Title, board.Content, board.Category, string(images), isPrivateInt, pinHash, now, now)
	if err != nil {
		return nil, fmt.Errorf("로컬 노트를 생성하지 못했습니다: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("생성된 노트 ID를 가져오지 못했습니다: %w", err)
	}
	raw, err := s.getBoardRaw(int(id))
	if err != nil {
		return nil, err
	}
	unlocked := raw.BoardRead
	unlocked.IsLocked = false
	return &unlocked, nil
}

// GetBoard ID로 노트를 조회한다. 비공개 노트는 잠긴 상태로 반환한다.
func (s *Store) GetBoard(id int) (*api.BoardRead, error) {
	raw, err := s.getBoardRaw(id)
	if err != nil {
		return nil, err
	}
	masked := maskBoardIfPrivate(raw.BoardRead)
	return &masked, nil
}

// UnlockBoard PIN을 검증하고 잠금 해제된 노트를 반환한다.
func (s *Store) UnlockBoard(id int, pin string) (*api.BoardRead, error) {
	raw, err := s.getBoardRaw(id)
	if err != nil {
		return nil, err
	}
	if raw.IsPrivate && !verifyPin(pin, raw.pinHash) {
		return nil, fmt.Errorf("비밀번호가 일치하지 않습니다")
	}
	unlocked := raw.BoardRead
	unlocked.IsLocked = false
	return &unlocked, nil
}

func (s *Store) getBoardRaw(id int) (*rawBoard, error) {
	row := s.db.QueryRow(`
		SELECT id, title, content, category, images, is_private, pin_hash, created_at, updated_at
		FROM notes WHERE id = ?`, id)
	raw, err := scanBoard(row)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("노트를 찾을 수 없습니다: %d", id)
		}
		return nil, err
	}
	return &raw, nil
}

// SaveEmbedding 노트의 최신 임베딩을 저장한다.
func (s *Store) SaveEmbedding(record embedding.Record) error {
	_, err := s.db.Exec(`
		INSERT INTO note_embeddings (note_id, model, dimensions, vector, content_hash, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(note_id) DO UPDATE SET model = excluded.model, dimensions = excluded.dimensions,
		vector = excluded.vector, content_hash = excluded.content_hash, updated_at = excluded.updated_at`,
		record.NoteID, record.Model, record.Dimensions, embedding.Encode(record.Vector), record.ContentHash, record.UpdatedAt)
	if err != nil {
		return fmt.Errorf("노트 임베딩을 저장하지 못했습니다: %w", err)
	}
	return nil
}

// GetEmbeddings 저장된 모든 임베딩을 반환한다.
func (s *Store) GetEmbeddings() ([]embedding.Record, error) {
	rows, err := s.db.Query(`SELECT note_id, model, dimensions, vector, content_hash, updated_at FROM note_embeddings`)
	if err != nil {
		return nil, fmt.Errorf("노트 임베딩을 조회하지 못했습니다: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var records []embedding.Record
	for rows.Next() {
		var record embedding.Record
		var data []byte
		if err := rows.Scan(&record.NoteID, &record.Model, &record.Dimensions, &data, &record.ContentHash, &record.UpdatedAt); err != nil {
			return nil, fmt.Errorf("노트 임베딩을 읽지 못했습니다: %w", err)
		}
		record.Vector, err = embedding.Decode(data)
		if err != nil {
			return nil, fmt.Errorf("노트 임베딩을 복원하지 못했습니다: %w", err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("노트 임베딩 목록을 읽지 못했습니다: %w", err)
	}
	return records, nil
}

// UpdateBoard 지정된 필드만 노트를 수정한다.
func (s *Store) UpdateBoard(id int, update api.BoardUpdate) (*api.BoardRead, error) {
	raw, err := s.getBoardRaw(id)
	if err != nil {
		return nil, err
	}
	current := raw.BoardRead
	pinHash := raw.pinHash

	if current.IsPrivate {
		if update.CurrentPin == nil || !verifyPin(*update.CurrentPin, pinHash) {
			return nil, fmt.Errorf("비밀번호가 일치하지 않습니다")
		}
		if update.IsPrivate != nil && !*update.IsPrivate {
			current.IsPrivate = false
			pinHash = ""
		} else if update.Pin != nil {
			hashed, err := hashPin(*update.Pin)
			if err != nil {
				return nil, err
			}
			pinHash = hashed
		}
	} else {
		if update.IsPrivate != nil && *update.IsPrivate {
			if update.Pin == nil || *update.Pin == "" {
				return nil, fmt.Errorf("비공개 노트로 전환하려면 4자리 숫자 비밀번호가 필요합니다")
			}
			hashed, err := hashPin(*update.Pin)
			if err != nil {
				return nil, err
			}
			current.IsPrivate = true
			pinHash = hashed
		} else if update.Pin != nil {
			return nil, fmt.Errorf("일반 노트에는 비밀번호를 설정할 수 없습니다")
		}
	}

	if update.Title != nil {
		current.Title = *update.Title
	}
	if update.Content != nil {
		current.Content = *update.Content
	}
	if update.Category != nil {
		current.Category = *update.Category
	}
	if update.Images != nil {
		current.Images = *update.Images
	}
	images, err := json.Marshal(current.Images)
	if err != nil {
		return nil, fmt.Errorf("첨부파일 목록을 직렬화하지 못했습니다: %w", err)
	}
	isPrivateInt := 0
	var pinHashVal sql.NullString
	if current.IsPrivate {
		isPrivateInt = 1
		pinHashVal = sql.NullString{String: pinHash, Valid: true}
	}
	updatedAt := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := s.db.Exec(`
		UPDATE notes SET title = ?, content = ?, category = ?, images = ?, is_private = ?, pin_hash = ?, updated_at = ?
		WHERE id = ?`, current.Title, current.Content, current.Category, string(images), isPrivateInt, pinHashVal, updatedAt, id)
	if err != nil {
		return nil, fmt.Errorf("로컬 노트를 수정하지 못했습니다: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return nil, fmt.Errorf("노트를 찾을 수 없습니다: %d", id)
	}
	updatedRaw, err := s.getBoardRaw(id)
	if err != nil {
		return nil, err
	}
	unlocked := updatedRaw.BoardRead
	unlocked.IsLocked = false
	return &unlocked, nil
}

// DeleteBoard ID로 노트를 삭제한다.
func (s *Store) DeleteBoard(id int) error {
	return s.DeleteBoardWithPin(id, "")
}

// DeleteBoardWithPin PIN 검증 후 노트를 삭제한다.
func (s *Store) DeleteBoardWithPin(id int, pin string) error {
	raw, err := s.getBoardRaw(id)
	if err != nil {
		return err
	}
	if raw.IsPrivate && !verifyPin(pin, raw.pinHash) {
		return fmt.Errorf("비밀번호가 일치하지 않습니다")
	}

	result, err := s.db.Exec("DELETE FROM notes WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("로컬 노트를 삭제하지 못했습니다: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("삭제된 노트 수를 확인하지 못했습니다: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("노트를 찾을 수 없습니다: %d", id)
	}
	return nil
}

// GetFiles 현재 저장된 모든 첨부파일을 생성 시간 역순으로 반환한다.
func (s *Store) GetFiles() ([]api.FileRead, error) {
	rows, err := s.db.Query(`
		SELECT id, filename, original_filename, file_size, content_type, local_path, created_at
		FROM files ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("로컬 첨부파일 목록을 조회하지 못했습니다: %w", err)
	}
	defer func() { _ = rows.Close() }()

	files := make([]api.FileRead, 0)
	for rows.Next() {
		localFile, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		files = append(files, localFile.FileRead)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("로컬 첨부파일 목록을 읽지 못했습니다: %w", err)
	}
	return files, nil
}

// UploadFile 로컬 파일을 데이터 디렉토리에 복사하고 메타데이터를 저장한다.
func (s *Store) UploadFile(filePath string) (*api.FileRead, error) {
	source, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("파일을 열지 못했습니다: %w", err)
	}
	defer func() { _ = source.Close() }()

	stat, err := source.Stat()
	if err != nil {
		return nil, fmt.Errorf("파일 정보를 가져오지 못했습니다: %w", err)
	}
	if !stat.Mode().IsRegular() {
		return nil, fmt.Errorf("일반 파일만 첨부할 수 있습니다: %s", filePath)
	}
	originalName := filepath.Base(filePath)
	if originalName == "." || originalName == string(filepath.Separator) || originalName == "" {
		return nil, fmt.Errorf("유효하지 않은 파일명입니다: %s", filePath)
	}
	contentType := mime.TypeByExtension(filepath.Ext(originalName))
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := s.db.Exec(`
		INSERT INTO files (filename, original_filename, file_size, content_type, local_path, created_at)
		VALUES (?, ?, ?, ?, '', ?)`, originalName, originalName, stat.Size(), contentType, now)
	if err != nil {
		return nil, fmt.Errorf("첨부파일 정보를 저장하지 못했습니다: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("생성된 첨부파일 ID를 가져오지 못했습니다: %w", err)
	}
	destPath := filepath.Join(s.filesDir, fmt.Sprintf("%d_%s", id, originalName))
	dest, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		_, _ = s.db.Exec("DELETE FROM files WHERE id = ?", id)
		return nil, fmt.Errorf("첨부파일을 저장하지 못했습니다: %w", err)
	}
	_, copyErr := io.Copy(dest, source)
	closeErr := dest.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(destPath)
		_, _ = s.db.Exec("DELETE FROM files WHERE id = ?", id)
		if copyErr != nil {
			return nil, fmt.Errorf("첨부파일을 복사하지 못했습니다: %w", copyErr)
		}
		return nil, fmt.Errorf("첨부파일을 닫지 못했습니다: %w", closeErr)
	}

	if _, err := s.db.Exec("UPDATE files SET local_path = ? WHERE id = ?", destPath, id); err != nil {
		_ = os.Remove(destPath)
		_, _ = s.db.Exec("DELETE FROM files WHERE id = ?", id)
		return nil, fmt.Errorf("첨부파일 경로를 저장하지 못했습니다: %w", err)
	}
	localFile, err := s.getFile(int(id))
	if err != nil {
		return nil, err
	}
	return &localFile.FileRead, nil
}

func (s *Store) getFile(id int) (*localFile, error) {
	row := s.db.QueryRow(`
		SELECT id, filename, original_filename, file_size, content_type, local_path, created_at
		FROM files WHERE id = ?`, id)
	file, err := scanFile(row)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("첨부파일을 찾을 수 없습니다: %d", id)
		}
		return nil, err
	}
	return &file, nil
}

// DeleteFile 첨부파일과 노트의 해당 첨부파일 참조를 함께 삭제한다.
func (s *Store) DeleteFile(id int) error {
	file, err := s.getFile(id)
	if err != nil {
		return err
	}
	if err := os.Remove(file.localPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("첨부파일을 삭제하지 못했습니다: %w", err)
	}
	if _, err := s.db.Exec("DELETE FROM files WHERE id = ?", id); err != nil {
		return fmt.Errorf("첨부파일 정보를 삭제하지 못했습니다: %w", err)
	}
	return nil
}

// DownloadFile 첨부파일을 지정된 디렉토리에 복사한다.
func (s *Store) DownloadFile(fileID int, destDir, filename string) (string, error) {
	file, err := s.getFile(fileID)
	if err != nil {
		return "", err
	}
	if filename == "" {
		filename = file.OriginalFilename
	}
	filename = filepath.Base(filepath.Clean(filename))
	if filename == "." || filename == "" {
		filename = fmt.Sprintf("downloaded_file_%d", fileID)
	}
	destPath := filepath.Join(destDir, filename)
	source, err := os.Open(file.localPath)
	if err != nil {
		return "", fmt.Errorf("첨부파일을 열지 못했습니다: %w", err)
	}
	defer func() { _ = source.Close() }()
	dest, err := os.Create(destPath)
	if err != nil {
		return "", fmt.Errorf("다운로드 파일을 생성하지 못했습니다: %w", err)
	}
	if _, err := io.Copy(dest, source); err != nil {
		_ = dest.Close()
		return "", fmt.Errorf("첨부파일을 복사하지 못했습니다: %w", err)
	}
	if err := dest.Close(); err != nil {
		return "", fmt.Errorf("다운로드 파일을 닫지 못했습니다: %w", err)
	}
	return destPath, nil
}

// DownloadFileTemp 첨부파일을 임시 파일로 복사한다.
func (s *Store) DownloadFileTemp(fileID int, ext string) (string, error) {
	file, err := s.getFile(fileID)
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp("", fmt.Sprintf("note_img_*%s", ext))
	if err != nil {
		return "", fmt.Errorf("임시 파일을 생성하지 못했습니다: %w", err)
	}
	source, err := os.Open(file.localPath)
	if err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return "", fmt.Errorf("첨부파일을 열지 못했습니다: %w", err)
	}
	_, copyErr := io.Copy(tmp, source)
	_ = source.Close()
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmp.Name())
		if copyErr != nil {
			return "", fmt.Errorf("임시 파일을 쓰지 못했습니다: %w", copyErr)
		}
		return "", fmt.Errorf("임시 파일을 닫지 못했습니다: %w", closeErr)
	}
	return tmp.Name(), nil
}

// GetFileStream 첨부파일 스트림과 크기를 반환한다.
func (s *Store) GetFileStream(fileID int) (io.ReadCloser, int64, error) {
	file, err := s.getFile(fileID)
	if err != nil {
		return nil, 0, err
	}
	stream, err := os.Open(file.localPath)
	if err != nil {
		return nil, 0, fmt.Errorf("첨부파일을 열지 못했습니다: %w", err)
	}
	return stream, int64(file.FileSize), nil
}

type localFile struct {
	api.FileRead
	localPath string
}

type fileRowScanner interface {
	Scan(dest ...any) error
}

func scanFile(row fileRowScanner) (localFile, error) {
	var file localFile
	var localPath string
	if err := row.Scan(&file.ID, &file.Filename, &file.OriginalFilename,
		&file.FileSize, &file.ContentType, &localPath, &file.CreatedAt); err != nil {
		return localFile{}, fmt.Errorf("로컬 첨부파일을 읽지 못했습니다: %w", err)
	}
	file.localPath = localPath
	file.URL = "file://" + filepath.ToSlash(localPath)
	return file, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

type rawBoard struct {
	api.BoardRead
	pinHash string
}

func maskBoardIfPrivate(b api.BoardRead) api.BoardRead {
	if b.IsPrivate {
		b.Content = ""
		b.Images = []string{}
		b.IsLocked = true
	}
	return b
}

func scanBoard(row rowScanner) (rawBoard, error) {
	var raw rawBoard
	var images string
	var isPrivateInt int
	var pinHash sql.NullString
	if err := row.Scan(&raw.ID, &raw.Title, &raw.Content, &raw.Category,
		&images, &isPrivateInt, &pinHash, &raw.CreatedAt, &raw.UpdatedAt); err != nil {
		return rawBoard{}, fmt.Errorf("로컬 노트를 읽지 못했습니다: %w", err)
	}
	raw.IsPrivate = isPrivateInt != 0
	if pinHash.Valid {
		raw.pinHash = pinHash.String
	}
	if err := json.Unmarshal([]byte(images), &raw.Images); err != nil {
		return rawBoard{}, fmt.Errorf("첨부파일 목록을 역직렬화하지 못했습니다: %w", err)
	}
	return raw, nil
}
