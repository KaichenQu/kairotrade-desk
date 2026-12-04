package localmodel

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (s *Service) dir() string { return filepath.Join(s.App.Root, "data", "local-model") }
func (s *Service) credentialPath(owner string) string {
	h := sha256.Sum256([]byte(owner))
	return filepath.Join(s.dir(), fmt.Sprintf("%x.json", h[:]))
}

func (s *Service) hostID() (string, error) {
	if err := os.MkdirAll(s.dir(), 0700); err != nil {
		return "", err
	}
	if info, err := os.Lstat(s.dir()); err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return "", errors.New("insecure local model directory")
	}
	path := filepath.Join(s.dir(), "host-id")
	if info, err := os.Lstat(path); err == nil && (!info.Mode().IsRegular() || info.Mode().Perm() != 0600) {
		return "", errors.New("insecure host ID file")
	}
	b, err := os.ReadFile(path)
	if err == nil {
		value := strings.TrimSpace(string(b))
		if strings.HasPrefix(value, "urn:uuid:") {
			return value, nil
		}
		return "", errors.New("invalid host ID")
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	uuid := make([]byte, 16)
	if _, err := rand.Read(uuid); err != nil {
		return "", err
	}
	uuid[6] = uuid[6]&0x0f | 0x40
	uuid[8] = uuid[8]&0x3f | 0x80
	value := fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", uuid[:4], uuid[4:6], uuid[6:8], uuid[8:10], uuid[10:])
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		return "", err
	}
	return value, nil
}

func (s *Service) read(owner string) (*Credential, error) {
	info, err := os.Lstat(s.credentialPath(owner))
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return nil, errors.New("insecure local credential file")
	}
	b, err := os.ReadFile(s.credentialPath(owner))
	if err != nil {
		return nil, err
	}
	var c Credential
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	if c.Owner != owner || c.ClientID == "" || c.Subject == "" {
		return nil, errors.New("invalid local credential")
	}
	return &c, nil
}

func (s *Service) write(owner string, c *Credential) error {
	return s.writePrivate(s.credentialPath(owner), c)
}

func (s *Service) writePrivate(path string, value any) error {
	if err := os.MkdirAll(s.dir(), 0700); err != nil {
		return err
	}
	if info, err := os.Lstat(s.dir()); err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return errors.New("insecure local model directory")
	}
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir(), "credential-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
