package store

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"newzdex/internal/i18n"
)

// recommended by OWASP for PBKDF2-HMAC-SHA256
const pbkdf2Iterations = 600_000

func hashPassword(password string) (string, error) {
	if utf8.RuneCountInString(password) < 8 {
		return "", i18n.E("error.password_short")
	}
	if len(password) > 1024 {
		return "", i18n.E("error.password_long")
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	key, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Iterations, 32)
	enc := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdf2Iterations, enc(salt), enc(key)), err
}

func checkPassword(stored, password string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 {
		// do as much work as for real accounts, so that the response time reveals nothing
		pbkdf2.Key(sha256.New, password, make([]byte, 16), pbkdf2Iterations, 32)
		return false
	}
	iterations, _ := strconv.Atoi(parts[1])
	salt, _ := base64.RawStdEncoding.DecodeString(parts[2])
	want, _ := base64.RawStdEncoding.DecodeString(parts[3])
	got, err := pbkdf2.Key(sha256.New, password, salt, iterations, 32)
	return err == nil && len(want) == 32 && subtle.ConstantTimeCompare(got, want) == 1
}
