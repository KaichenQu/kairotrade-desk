package terminal

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"kairotrade/internal/core"
)

var profileName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$`)
var sessionID = regexp.MustCompile(`^[a-f0-9]{32}$`)

type Config struct {
	Owner          string `json:"owner"`
	Provider       string `json:"provider"`
	BaseURL        string `json:"baseUrl,omitempty"`
	Model          string `json:"model,omitempty"`
	ClaudeIdentity string `json:"claudeIdentity,omitempty"`
}

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Session struct {
	ID       string    `json:"id"`
	Updated  time.Time `json:"updated"`
	Messages []Message `json:"messages"`
}

type Store struct {
	Root   string
	unlock func()
}

func (s *Store) Close() {
	if s.unlock != nil {
		s.unlock()
		s.unlock = nil
	}
}

func opaqueID() (string, error) {
	b := make([]byte, 16)
	_, err := rand.Read(b)
	return hex.EncodeToString(b), err
}

func privateDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return core.Copy("配置目录必须是本人可访问的普通目录，权限为 0700", "Use a configuration directory you own with permissions set to 0700.")
	}
	return nil
}

func OpenStore(root, profile string) (*Store, Config, error) {
	if !profileName.MatchString(profile) {
		return nil, Config{}, core.Copy("profile 仅支持 1–48 位字母、数字、下划线或连字符", "Use 1–48 letters, digits, underscores, or hyphens for the profile.")
	}
	if root == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return nil, Config{}, err
		}
		root = filepath.Join(base, "kairotrade")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, Config{}, err
	}
	store := &Store{Root: filepath.Join(root, "profiles", profile)}
	for _, dir := range []string{root, filepath.Join(root, "profiles")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, Config{}, err
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
			return nil, Config{}, core.Copy("配置上层目录不能是符号链接或允许其他用户写入", "Use a parent directory that is not a symlink and cannot be written by other users.")
		}
	}
	if err := privateDir(store.Root); err != nil {
		return nil, Config{}, err
	}
	store.unlock, err = lockProfile(store.Root)
	if err != nil {
		return nil, Config{}, err
	}
	var config Config
	err = store.read("config.json", &config)
	if errors.Is(err, os.ErrNotExist) {
		owner, e := opaqueID()
		if e != nil {
			store.Close()
			return nil, Config{}, e
		}
		config = Config{Owner: "cli-" + owner, Provider: "codex"}
		err = store.SaveConfig(config)
	}
	if err == nil && (!strings.HasPrefix(config.Owner, "cli-") || !sessionID.MatchString(strings.TrimPrefix(config.Owner, "cli-"))) {
		err = core.Copy("本机配置 ID 无效，请使用新的 profile", "The local profile ID is invalid. Choose a new profile.")
	}
	if err != nil {
		store.Close()
	}
	return store, config, err
}

func (s *Store) read(name string, value any) error {
	path := filepath.Join(s.Root, name)
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 2<<20 {
		return core.Copy("配置或会话文件权限、类型或大小不正确", "Check the permissions, type, and size of the configuration or session file.")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewDecoder(io.LimitReader(f, 2<<20)).Decode(value)
}

func (s *Store) write(name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil || len(data) > 2<<20 {
		return core.Copy("本机会话超过 2 MiB，无法保存", "Sessions larger than 2 MiB cannot be saved.")
	}
	dir := filepath.Dir(filepath.Join(s.Root, name))
	if err := privateDir(dir); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".write-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(s.Root, name))
}

func (s *Store) SaveConfig(c Config) error { return s.write("config.json", c) }

func (s *Store) SaveSession(session Session) error {
	if !sessionID.MatchString(session.ID) {
		return core.Copy("会话 ID 无效", "Invalid session ID.")
	}
	session.Updated = time.Now().UTC()
	return s.write(filepath.Join("sessions", session.ID+".json"), session)
}

func (s *Store) Sessions() ([]Session, error) {
	entries, err := os.ReadDir(filepath.Join(s.Root, "sessions"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(entries) > 1000 {
		return nil, core.Copy("会话目录超过 1000 项，请先整理本机会话", "Remove old sessions before exceeding 1,000 saved sessions.")
	}
	var sessions []Session
	for _, entry := range entries {
		id := strings.TrimSuffix(entry.Name(), ".json")
		if !sessionID.MatchString(id) {
			continue
		}
		var session Session
		if err := s.read(filepath.Join("sessions", entry.Name()), &session); err != nil {
			return nil, core.Copy("读取会话 %s 失败", "Could not read session %s.").Format(id)
		}
		if session.ID != id {
			return nil, core.Copy("会话 ID 不一致", "The session ID does not match the file.")
		}
		sessions = append(sessions, session)
	}
	return sessions, nil
}
