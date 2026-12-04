package core

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
)

// PublicKey is for validated public identifiers; private inputs must never enter id.
func PublicKey(kind, id string) string { return "public:" + kind + ":v1:" + id }

func PrivateKey(user, kind, id string) (string, error) {
	if strings.TrimSpace(user) == "" {
		return "", errors.New("private cache owner required")
	}
	owner := sha256.Sum256([]byte(user))
	return fmt.Sprintf("private:%s:v1:%x:%s", kind, owner, id), nil
}
