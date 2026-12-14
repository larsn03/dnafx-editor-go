package device_test

import (
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/larsn03/dnafx-editor-go/device"
	"github.com/larsn03/dnafx-editor-go/device/fake"
)

func TestConnectFake(t *testing.T) {
	t.Parallel()
	s := device.New(fake.New())
	defer s.Close()

	info, err := s.Connect()
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "DNAfx GiT Advanced" {
		t.Errorf("Name = %q", info.Name)
	}
	if info.Firmware != "V1.0.0" {
		t.Errorf("Firmware = %q", info.Firmware)
	}
	if len(info.Raw) == 0 {
		t.Error("Raw must keep the untouched payload")
	}
}

func TestSelectRoundtrip(t *testing.T) {
	t.Parallel()
	f := fake.New()
	s := device.New(f)
	defer s.Close()
	if _, err := s.Connect(); err != nil {
		t.Fatal(err)
	}

	f2, err := s.ExchangeWrite(device.CmdSelectPreset, []byte{42}, device.ReplyPreset)
	if err != nil {
		t.Fatal(err)
	}
	if len(f2.Data) != 1 || f2.Data[0] != 42 {
		t.Errorf("reply %v", f2)
	}
	if f.Selected() != 42 {
		t.Errorf("emulator selected %d, want 42", f.Selected())
	}
}

// TestWriteNeverAutoRetries: SPEC §3.2 — write verbs get exactly one attempt;
// read verbs are resent up to ReadAttempts times. We use a command the
// emulator ignores to observe how many request frames actually arrive.
func TestWriteNeverAutoRetries(t *testing.T) {
	t.Parallel()
	f := &requestCounter{done: make(chan struct{})}
	s := device.New(f)
	defer s.Close()

	_, err := s.ExchangeWrite(device.CmdInputLevel, []byte{5, 0}, device.ReplyInputLevel)
	if !errors.Is(err, device.ErrTimeout) {
		t.Fatalf("want timeout, got %v", err)
	}
	if f.n != 1 {
		t.Errorf("write attempts = %d, want 1", f.n)
	}

	_, err = s.ExchangeRead(device.CmdInputLevel, []byte{5, 0}, device.ReplyInputLevel)
	if !errors.Is(err, device.ErrTimeout) {
		t.Fatalf("want timeout, got %v", err)
	}
	if f.n != 1+device.ReadAttempts {
		t.Errorf("read attempts = %d, want %d", f.n, 1+device.ReadAttempts)
	}
}

// requestCounter counts output reports and never answers. Small command
// frames fit in one report, so reports == attempts.
type requestCounter struct {
	n    int
	done chan struct{}
	once sync.Once
}

func (c *requestCounter) WriteReport(r []byte) error {
	c.n++
	return nil
}

func (c *requestCounter) ReadReport() ([]byte, error) {
	<-c.done // park the reader until Close
	return nil, io.EOF
}

func (c *requestCounter) Close() error {
	c.once.Do(func() { close(c.done) })
	return nil
}

func (c *requestCounter) Description() string { return "request counter" }
