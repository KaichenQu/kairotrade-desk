package terminal

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestKeyboardDecodesArrowsUTF8AndPasteBoundaries(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "keys")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString("\x1b[A\x1b[B\x1b[C\x1b[D\x1bOH\x1bOF\x1b[3~中8\r\x1b[200~\x1b[201~\x03\x04"); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	k := &keyboard{file: file}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, want := range []terminalKey{{name: "up"}, {name: "down"}, {name: "right"}, {name: "left"}, {name: "home"}, {name: "end"}, {name: "delete"}, {text: '中'}, {text: '8'}, {name: "enter"}, {name: "paste-start"}, {name: "paste-end"}, {name: "cancel"}, {name: "eof"}} {
		got, err := k.key(ctx)
		if err != nil || got != want {
			t.Fatalf("got %+v, want %+v: %v", got, want, err)
		}
	}
}

func TestStandaloneEscapeDoesNotWaitForAnotherKey(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "escape")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.Write([]byte{27}); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := (&keyboard{file: file}).key(ctx)
	if err != nil || got.name != "escape" {
		t.Fatal("standalone escape did not cancel", got, err)
	}
}
