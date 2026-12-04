package core

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"
)

type App struct {
	readiness            readinessState
	streams              streamSet
	inflight             sync.WaitGroup
	upstreamOnce         sync.Once
	upstream             *Upstream
	Logger               *slog.Logger
	KnowledgeReady       func() bool
	Root                 string
	KnowledgeFS          fs.FS
	Env                  map[string]string
	Client               *http.Client
	Cache                *Cache
	ReserveCredits       func(context.Context, string, string, int) (CreditReservation, error)
	StartCredits         func(context.Context, string, string) (bool, error)
	FinishCredits        func(context.Context, string, string, string, int) (CreditSettlement, error)
	FinishMeteredCredits func(context.Context, string, string, string, int) (CreditSettlement, error)
	CurrentPlan          func(context.Context, string) (string, error)
	ReservePlanStrong    func(context.Context, string) (string, int, error)
	ReleasePlanStrong    func(context.Context, string, string) error
	HistoryBlock         func(context.Context, string, string) (string, error)
}

func (a *App) Get(key, fallback string) string {
	if v := a.Env[key]; v != "" {
		return v
	}
	return fallback
}

// IsOwner reports whether user is the site owner: OWNER_USER_ID when set, else a case-insensitive OWNER_EMAIL match.
func (a *App) IsOwner(user User) bool {
	if user.ID == "" {
		return false
	}
	if id := a.Get("OWNER_USER_ID", ""); id != "" {
		return user.ID == id
	}
	email := strings.TrimSpace(a.Get("OWNER_EMAIL", ""))
	return email != "" && strings.EqualFold(strings.TrimSpace(user.Email), email)
}

type CreditDecision struct {
	Allowed      bool    `json:"allowed"`
	WithinFree   bool    `json:"withinFree"`
	Balance      float64 `json:"balance,omitempty"`
	Need         int     `json:"need,omitempty"`
	BalanceUnits int64   `json:"balanceUnits,omitempty"`
	NeedUnits    int64   `json:"needUnits,omitempty"`
	Code         string  `json:"code,omitempty"`
	ResetAt      string  `json:"resetAt,omitempty"`
}

type User struct {
	ID    string
	Email string
}

type userKey struct{}

func UserFrom(ctx context.Context) User { u, _ := ctx.Value(userKey{}).(User); return u }

func WithUser(ctx context.Context, u User) context.Context {
	logUser(ctx, u)
	return context.WithValue(ctx, userKey{}, u)
}
