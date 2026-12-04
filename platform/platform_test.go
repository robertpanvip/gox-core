package platform

import (
	"errors"
	"sync"
	"testing"
)

func TestNoopFallback(t *testing.T) {
	if _, err := Clipboard.Text(); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Clipboard.Text: want ErrUnsupported, got %v", err)
	}
	if _, err := Dialog.OpenFile(OpenOptions{}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Dialog.OpenFile: want ErrUnsupported, got %v", err)
	}
	if err := Notify.Send(Notification{}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Notify.Send: want ErrUnsupported, got %v", err)
	}
	if err := Shell.OpenURL("https://x"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Shell.OpenURL: want ErrUnsupported, got %v", err)
	}
	if err := WindowCtl.SetTitle("x"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("WindowCtl.SetTitle: want ErrUnsupported, got %v", err)
	}
	if _, err := Screen.All(); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Screen.All: want ErrUnsupported, got %v", err)
	}
	if _, err := Updater.Check(); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Updater.Check: want ErrUnsupported, got %v", err)
	}
}

type fakeClipboard struct{ text string }

func (f *fakeClipboard) Text() (string, error)         { return f.text, nil }
func (f *fakeClipboard) SetText(t string) error        { f.text = t; return nil }
func (f *fakeClipboard) Image() ([]byte, error)        { return nil, nil }
func (f *fakeClipboard) SetImage([]byte) error         { return nil }
func (f *fakeClipboard) HTML() (string, string, error) { return "", "", nil }
func (f *fakeClipboard) SetHTML(string, string) error  { return nil }
func (f *fakeClipboard) Clear() error                  { return nil }

func TestRegisterAndReset(t *testing.T) {
	defer Clipboard.Set(nil)
	f := &fakeClipboard{}
	Clipboard.Set(f)
	if err := Clipboard.SetText("hello"); err != nil {
		t.Fatal(err)
	}
	if got, _ := Clipboard.Text(); got != "hello" {
		t.Fatalf("want hello, got %q", got)
	}
	Clipboard.Set(nil)
	if _, err := Clipboard.Text(); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("after reset want ErrUnsupported, got %v", err)
	}
}

func TestConcurrentRegisterRead(t *testing.T) {
	defer Clipboard.Set(nil)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				Clipboard.Set(&fakeClipboard{text: "x"})
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_, _ = Clipboard.Text()
			}
		}()
	}
	wg.Wait()
}
