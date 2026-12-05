package cmd

import (
	"fmt"
	"io"
	"os"
	"strings"

	"note_cli/api"

	"github.com/charmbracelet/huh"
)

const maxPinAttempts = 3

var pinPromptFn = defaultPromptPin

// validatePin 4자리 숫자 비밀번호 형식을 검증한다.
func validatePin(pin string) error {
	if len(pin) != 4 {
		return fmt.Errorf("비밀번호는 숫자 4자리여야 합니다")
	}
	for i := 0; i < len(pin); i++ {
		if pin[i] < '0' || pin[i] > '9' {
			return fmt.Errorf("비밀번호는 숫자 4자리여야 합니다")
		}
	}
	return nil
}

func defaultPromptPin(title string) (string, error) {
	var pin string
	err := huh.NewInput().
		Title(title).
		EchoMode(huh.EchoModePassword).
		Validate(func(s string) error {
			return validatePin(strings.TrimSpace(s))
		}).
		Value(&pin).
		Run()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(pin), nil
}

// resolvePinFlag --pin, --pin-stdin, --pin-file 중 지정된 소스로 PIN을 읽는다.
func resolvePinFlag(flagVal string, fromStdin bool, filePath string, stdin io.Reader) (string, bool, error) {
	count := 0
	if flagVal != "" {
		count++
	}
	if fromStdin {
		count++
	}
	if filePath != "" {
		count++
	}
	if count > 1 {
		return "", false, fmt.Errorf("--pin, --pin-stdin, --pin-file 플래그는 동시에 하나만 지정할 수 있습니다")
	}
	if count == 0 {
		return "", false, nil
	}

	var pin string
	var err error
	switch {
	case flagVal != "":
		statusf("경고: --pin 플래그는 셸 히스토리나 프로세스 목록에 노출될 수 있습니다. --pin-stdin 또는 --pin-file 사용을 권장합니다.")
		pin = strings.TrimSpace(flagVal)
	case fromStdin:
		pin, err = readPasswordStdin(stdin)
		if err != nil {
			return "", true, fmt.Errorf("표준 입력에서 PIN을 읽지 못했습니다: %w", err)
		}
	case filePath != "":
		pin, err = readPasswordFile(filePath)
		if err != nil {
			return "", true, fmt.Errorf("PIN 파일(%s)을 읽지 못했습니다: %w", filePath, err)
		}
	}

	if err := validatePin(pin); err != nil {
		return "", true, err
	}
	return pin, true, nil
}

func promptPin(title string) (string, error) {
	if err := requirePrompt("PIN을 지정하세요: --pin-stdin 또는 --pin-file"); err != nil {
		return "", err
	}
	return pinPromptFn(title)
}

func promptPinWithConfirm() (string, error) {
	if err := requirePrompt("private 노트를 생성하려면 --pin-stdin 또는 --pin-file로 4자리 PIN을 지정하세요"); err != nil {
		return "", err
	}
	pin, err := pinPromptFn("설정할 4자리 숫자 비밀번호를 입력하세요")
	if err != nil {
		return "", err
	}
	if err := validatePin(pin); err != nil {
		return "", err
	}
	confirm, err := pinPromptFn("비밀번호 4자리를 다시 입력하세요")
	if err != nil {
		return "", err
	}
	if pin != confirm {
		return "", fmt.Errorf("비밀번호가 일치하지 않습니다")
	}
	return pin, nil
}

// resolveOrPromptPin 플래그가 있으면 사용하고, 없으면 대화형으로 입력받는다.
func resolveOrPromptPin(flagVal string, fromStdin bool, filePath string, stdin io.Reader, title string) (string, error) {
	pin, provided, err := resolvePinFlag(flagVal, fromStdin, filePath, stdin)
	if err != nil {
		return "", err
	}
	if provided {
		return pin, nil
	}
	return promptPin(title)
}

// unlockNoteWithPin 잠긴 노트를 플래그 또는 대화형 입력(최대 3회)으로 잠금 해제한다.
func unlockNoteWithPin(client NoteStore, id int, flagVal string, fromStdin bool, filePath string, stdin io.Reader) (*api.BoardRead, string, error) {
	pin, provided, err := resolvePinFlag(flagVal, fromStdin, filePath, stdin)
	if err != nil {
		return nil, "", err
	}
	if provided {
		unlocked, unlockErr := client.UnlockBoard(id, pin)
		if unlockErr != nil {
			return nil, "", unlockErr
		}
		return unlocked, pin, nil
	}

	if err := requirePrompt("비공개 노트를 열려면 --pin-stdin 또는 --pin-file로 4자리 PIN을 지정하세요"); err != nil {
		return nil, "", err
	}

	var lastErr error
	for attempt := 1; attempt <= maxPinAttempts; attempt++ {
		entered, promptErr := pinPromptFn(fmt.Sprintf("비밀번호 4자리를 입력하세요 (%d/%d)", attempt, maxPinAttempts))
		if promptErr != nil {
			return nil, "", promptErr
		}
		if err := validatePin(entered); err != nil {
			lastErr = err
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		unlocked, unlockErr := client.UnlockBoard(id, entered)
		if unlockErr == nil {
			return unlocked, entered, nil
		}
		lastErr = unlockErr
		fmt.Fprintf(os.Stderr, "잠금 해제 실패: %v\n", unlockErr)
	}
	return nil, "", fmt.Errorf("비밀번호 확인에 %d회 실패했습니다: %w", maxPinAttempts, lastErr)
}
