package core

import (
	"context"
	"io"
	"testing"
	"time"
)

func TestActiveStreamResetsIdleDeadlineAndCloseStopsWatchdog(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	read, write := io.Pipe()
	body := IdleBody(read, cancel, 80*time.Millisecond)
	defer write.Close()
	go func() {
		for i := 0; i < 4; i++ {
			_, _ = write.Write([]byte("x"))
			time.Sleep(30 * time.Millisecond)
		}
	}()
	for i := 0; i < 4; i++ {
		var b [1]byte
		if _, err := body.Read(b[:]); err != nil {
			t.Fatal(err)
		}
	}
	body.Close()
	select {
	case <-ctx.Done():
		t.Fatal("closed body retained idle watchdog")
	case <-time.After(120 * time.Millisecond):
	}
}
