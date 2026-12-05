package local

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

const (
	pinIterations = 210000
	pinSaltBytes  = 16
	pinKeyBytes   = 32
)

// ValidatePin 4자리 숫자 PIN 형식을 검증한다.
func ValidatePin(pin string) error {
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

func hashPin(pin string) (string, error) {
	if err := ValidatePin(pin); err != nil {
		return "", err
	}
	salt := make([]byte, pinSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("PIN 솔트를 생성하지 못했습니다: %w", err)
	}
	derived, err := pbkdf2.Key(sha256.New, pin, salt, pinIterations, pinKeyBytes)
	if err != nil {
		return "", fmt.Errorf("PIN 해시를 생성하지 못했습니다: %w", err)
	}
	return fmt.Sprintf("pbkdf2_sha256$%d$%s$%s",
		pinIterations,
		hex.EncodeToString(salt),
		hex.EncodeToString(derived),
	), nil
}

func verifyPin(pin, encoded string) bool {
	if err := ValidatePin(pin); err != nil {
		return false
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2_sha256" {
		return false
	}
	iters, err := strconv.Atoi(parts[1])
	if err != nil || iters <= 0 {
		return false
	}
	salt, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	expected, err := hex.DecodeString(parts[3])
	if err != nil {
		return false
	}
	derived, err := pbkdf2.Key(sha256.New, pin, salt, iters, len(expected))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(derived, expected) == 1
}
