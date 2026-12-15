// Package device speaks the pedal's command layer on top of a transport
// (SPEC §7). Read-only by construction: only Exchange verbs that the CLI
// explicitly invokes touch the device, and write retries are off by
// default (SPEC §3.2, §9).
package device

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/larsn03/dnafx-editor-go/device/protocol"
	"github.com/larsn03/dnafx-editor-go/device/transport"
)

const (
	// WritePacing is the minimum spacing between consecutive report writes;
	// community tools found the device happier with a small gap (SPEC §3.2).
	WritePacing = 2 * time.Millisecond
	// ReplyTimeout is the per-attempt wait for the expected reply.
	ReplyTimeout = 500 * time.Millisecond
	// WriteTimeout is the longer wait for flash-writing commands (the
	// hardware-verified editor allows 3 s for WRITE_PRESET).
	WriteTimeout = 3 * time.Second
	// ReadAttempts bounds resends of idempotent read commands only.
	ReadAttempts = 3

	framesQueue = 256
	pendingMax  = 64
)

var (
	ErrTimeout    = errors.New("no reply from device (timeout)")
	ErrClosed     = errors.New("device connection closed")
	ErrShortFrame = errors.New("short reply frame")
)

// Session serialises commands and demultiplexes replies.
type Session struct {
	d transport.Device

	parser *protocol.Parser
	frames chan protocol.Frame

	mu        sync.Mutex // serialises command exchanges
	lastWrite time.Time

	traceMu sync.Mutex
	trace   io.Writer

	pendingMu sync.Mutex
	pending   []protocol.Frame // replies nobody asked for yet (streams, device-initiated)

	closeOnce sync.Once
	done      chan struct{}
	readErr   error
}

// New starts a reader goroutine pumping decoded frames off d.
func New(d transport.Device) *Session {
	s := &Session{
		d:      d,
		parser: &protocol.Parser{},
		frames: make(chan protocol.Frame, framesQueue),
		done:   make(chan struct{}),
	}
	go s.readLoop()
	return s
}

// SetTrace logs every frame both ways to w (may be nil to disable).
func (s *Session) SetTrace(w io.Writer) {
	s.traceMu.Lock()
	s.trace = w
	s.traceMu.Unlock()
}

// Description exposes the underlying transport for user-facing output.
func (s *Session) Description() string { return s.d.Description() }

// Close releases the transport; the reader goroutine unwinds on the I/O error.
func (s *Session) Close() error {
	var err error
	s.closeOnce.Do(func() {
		err = s.d.Close()
		close(s.done)
	})
	return err
}

// DeviceInfo is the decoded CONNECT reply. Only the 32-byte name is
// hardware-verified; the version fields are best-effort per SPEC §4/§6.
type DeviceInfo struct {
	Name     string
	Firmware string
	Hardware string
	Software string
	Raw      []byte
}

// Connect performs the hello handshake and returns device identity.
// Retries are allowed here: CONNECT is idempotent and writes nothing.
func (s *Session) Connect() (*DeviceInfo, error) {
	// Official hello: a zero report first (init1 in the C reference), then
	// the CONNECT frame. Reproduced verbatim to match known-good behaviour.
	hello := make([]byte, protocol.ReportSize)
	hello[0] = 0x08
	if err := s.sendRaw(hello); err != nil {
		return nil, fmt.Errorf("connect hello: %w", err)
	}
	f, err := s.ExchangeRead(CmdConnect, []byte{0x00}, ReplyInfo)
	if err != nil {
		return nil, fmt.Errorf("connect handshake: %w", err)
	}
	return ParseInfo(f.Data), nil
}

// ParseInfo decodes the CONNECT reply payload.
func ParseInfo(data []byte) *DeviceInfo {
	di := &DeviceInfo{Raw: append([]byte(nil), data...)}
	if len(data) >= 32 {
		di.Name = asciiTrim(data[:32])
	}
	for i, dst := range []*string{&di.Firmware, &di.Hardware, &di.Software} {
		off := 32 + i*7
		if len(data) >= off+7 {
			if v := asciiTrim(data[off : off+7]); looksVersion(v) {
				*dst = v
			}
		}
	}
	return di
}

// ExchangeRead sends cmd and waits for want, resending up to ReadAttempts
// times (safe only for commands that change nothing on the device).
func (s *Session) ExchangeRead(cmd byte, data []byte, want byte) (*protocol.Frame, error) {
	return s.exchange(cmd, data, want, ReadAttempts, ReplyTimeout)
}

// ExchangeWrite sends cmd once and waits for want. Write commands are never
// auto-retried (SPEC §3.2): a timeout is reported, and the caller decides.
func (s *Session) ExchangeWrite(cmd byte, data []byte, want byte) (*protocol.Frame, error) {
	return s.exchange(cmd, data, want, 1, WriteTimeout)
}

// SendFire sends a frame without waiting for any reply (PAGE switches and
// live module writes are unsolicited-reply commands on the device).
func (s *Session) SendFire(cmd byte, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.send(protocol.Build(cmd, data))
}

// Collect gathers frames with opcode want until count have arrived or the
// stream goes silent for idle (whichever comes first). It is the READ_ALL
// stream reader: a quiet bus, not a fixed count, ends the transfer — exactly
// the strategy the hardware-verified WebHID editor uses.
func (s *Session) Collect(want byte, count int, idle, total time.Duration) []protocol.Frame {
	var out []protocol.Frame
	deadline := time.Now().Add(total)
	idleT := time.NewTimer(idle)
	defer idleT.Stop()
	for len(out) < count {
		select {
		case f, ok := <-s.frames:
			if !ok {
				return out
			}
			if f.Cmd == want {
				out = append(out, f)
				if !idleT.Stop() {
					select {
					case <-idleT.C:
					default:
					}
				}
				idleT.Reset(idle)
			} else {
				s.buffer(f)
			}
		case <-idleT.C:
			if len(out) > 0 {
				return out // stream went quiet after data
			}
			if time.Now().After(deadline) {
				return out
			}
			idleT.Reset(idle)
		case <-s.done:
			return out
		}
		if time.Now().After(deadline) {
			return out
		}
	}
	return out
}

func (s *Session) exchange(cmd byte, data []byte, want byte, attempts int, timeout time.Duration) (*protocol.Frame, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	frame := protocol.Build(cmd, data)
	var lastErr error
	for range attempts {
		if err := s.send(frame); err != nil {
			return nil, err
		}
		f, err := s.await(want, timeout)
		if err == nil {
			return f, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("%s: %w", CmdName(cmd), lastErr)
}

func (s *Session) send(frame []byte) error {
	for _, r := range protocol.Chunk(frame) {
		if err := s.sendRaw(r); err != nil {
			return err
		}
	}
	return nil
}

// sendRaw writes one 64-byte report, honouring the pacing rule.
func (s *Session) sendRaw(r []byte) error {
	if d := time.Until(s.lastWrite.Add(WritePacing)); d > 0 {
		select {
		case <-time.After(d):
		case <-s.done:
			return ErrClosed
		}
	}
	if err := s.d.WriteReport(r); err != nil {
		return fmt.Errorf("transport write: %w", err)
	}
	s.lastWrite = time.Now()
	s.log("→", r)
	return nil
}

// await collects frames until the wanted opcode shows up. Unrelated frames
// (device-initiated changes, stream replies of other commands) are buffered
// in pending for the next caller.
func (s *Session) await(want byte, timeout time.Duration) (*protocol.Frame, error) {
	if f := s.take(want); f != nil {
		return f, nil
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case f := <-s.frames:
			if f.Cmd == want {
				return &f, nil
			}
			s.buffer(f)
		case <-timer.C:
			return nil, ErrTimeout
		case <-s.done:
			return nil, ErrClosed
		}
	}
}

func (s *Session) take(want byte) *protocol.Frame {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	for i, f := range s.pending {
		if f.Cmd == want {
			s.pending = append(s.pending[:i], s.pending[i+1:]...)
			return &f
		}
	}
	return nil
}

func (s *Session) buffer(f protocol.Frame) {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	if len(s.pending) >= pendingMax {
		s.pending = s.pending[1:]
	}
	s.pending = append(s.pending, f)
}

func (s *Session) readLoop() {
	for {
		r, err := s.d.ReadReport()
		if err != nil {
			s.readErr = err
			close(s.frames)
			return
		}
		payload := protocol.UnwrapReport(r)
		s.log("←", payload)
		for _, f := range s.parser.Push(payload) {
			select {
			case s.frames <- f:
			default:
				s.buffer(f) // queue overflow: keep, drop-oldest
			}
		}
	}
}

func (s *Session) log(dir string, b []byte) {
	s.traceMu.Lock()
	defer s.traceMu.Unlock()
	if s.trace == nil {
		return
	}
	fmt.Fprintf(s.trace, "%s %s %s\n", time.Now().Format("15:04:05.000"), dir, hex.EncodeToString(b))
}

func asciiTrim(b []byte) string {
	i := 0
	for ; i < len(b); i++ {
		if b[i] < 0x20 || b[i] == 0xFF {
			break
		}
	}
	return strings.TrimSpace(string(b[:i]))
}

func looksVersion(s string) bool {
	if s == "" || len(s) > 16 {
		return false
	}
	hasDigit := strings.ContainsAny(s, "0123456789")
	return hasDigit && !strings.ContainsAny(s, "\x00\xff")
}
