package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// LoadEnvironment preserves deployed inheritance until the protected provider cutover.
func LoadEnvironment() (string, map[string]string, error) {
	root, err := os.Getwd()
	if err != nil {
		return "", nil, err
	}
	if configured := os.Getenv("KAIRO_ROOT"); configured != "" {
		root, err = filepath.Abs(configured)
	}
	if err != nil {
		return "", nil, err
	}
	configRoot := root
	if configured := os.Getenv("KAIRO_CONFIG_ROOT"); configured != "" {
		configRoot, err = filepath.Abs(configured)
	}
	if err != nil {
		return "", nil, err
	}
	if os.Getenv("KAIRO_NO_ENV") != "true" {
		_ = godotenv.Load(filepath.Join(configRoot, ".env"))
	}
	env := map[string]string{}
	for _, item := range os.Environ() {
		if key, value, ok := strings.Cut(item, "="); ok {
			env[key] = value
		}
	}
	return root, env, nil
}

func RunWorker(ctx context.Context, app *App, name string, run func(context.Context)) {
	for ctx.Err() == nil {
		func() {
			defer func() {
				if recover() != nil {
					Logger(app).Error("worker_panic", "worker", name)
				}
			}()
			run(ctx)
		}()
		if ctx.Err() == nil {
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
			}
		}
	}
}
