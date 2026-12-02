// Package events provides Remedy's typed durable event bus.
package events

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"sync"
	"time"

	"github.com/AhmiDarrow/RemedyAI/native/go/secret"
)

const maxEventSize = 16 << 20

var ErrCorruptLog = errors.New("event log checksum mismatch")

type Event struct {
	Sequence uint64          `json:"sequence"`
	Type     string          `json:"type"`
	Source   string          `json:"source"`
	At       time.Time       `json:"at"`
	Data     json.RawMessage `json:"data,omitempty"`
}
type Filter struct {
	Types  map[string]bool
	Source string
}

func (f Filter) matches(event Event) bool {
	return (len(f.Types) == 0 || f.Types[event.Type]) && (f.Source == "" || f.Source == event.Source)
}

type Overflow uint8

const (
	DropNewest Overflow = iota
	DropOldest
	Disconnect
)

type Stats struct {
	Dropped      uint64
	Disconnected bool
}
type subscription struct {
	id       uint64
	filter   Filter
	overflow Overflow
	channel  chan Event
	stats    Stats
	closed   bool
}
type Subscription struct {
	bus *Bus
	id  uint64
	C   <-chan Event
}

func (s Subscription) Close() { s.bus.unsubscribe(s.id) }
func (s Subscription) Stats() Stats {
	s.bus.mu.RLock()
	defer s.bus.mu.RUnlock()
	sub := s.bus.subscribers[s.id]
	if sub == nil {
		return Stats{Disconnected: true}
	}
	return sub.stats
}

type Bus struct {
	mu          sync.RWMutex
	path        string
	file        *os.File
	events      []Event
	next        uint64
	subscribers map[uint64]*subscription
	nextSub     uint64
}

func Open(path string) (*Bus, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	bus := &Bus{path: path, file: file, next: 1, subscribers: make(map[uint64]*subscription)}
	valid, err := bus.replayDisk()
	if errors.Is(err, ErrCorruptLog) {
		// A record that does not check out ends the log: the process was stopped
		// in the middle of a write. Everything before it is good, so keep that,
		// put the rest aside for anyone who wants to look, and start. Refusing to
		// start here left the whole app down until someone repaired the file by hand.
		if qErr := quarantineTail(file, path, valid); qErr != nil {
			file.Close()
			return nil, fmt.Errorf("%w (and the damaged part could not be set aside: %v)", err, qErr)
		}
		err = nil
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if info.Size() != valid {
		if err := file.Truncate(valid); err != nil {
			file.Close()
			return nil, err
		}
	}
	_, err = file.Seek(0, io.SeekEnd)
	if err != nil {
		file.Close()
		return nil, err
	}
	return bus, nil
}

// quarantineTail copies what follows the last good record to
// "<path>.damaged-<unix time>". Open then truncates the log to the good part.
func quarantineTail(file *os.File, path string, valid int64) error {
	if _, err := file.Seek(valid, io.SeekStart); err != nil {
		return err
	}
	out, err := os.OpenFile(fmt.Sprintf("%s.damaged-%d", path, time.Now().Unix()), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, file)
	if cErr := out.Close(); err == nil {
		err = cErr
	}
	return err
}

func (b *Bus) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, sub := range b.subscribers {
		close(sub.channel)
		delete(b.subscribers, id)
	}
	return b.file.Close()
}

func (b *Bus) Publish(event Event) (Event, error) {
	if event.Type == "" || event.Source == "" {
		return Event{}, errors.New("invalid event")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	event.Sequence = b.next
	if event.At.IsZero() {
		event.At = time.Now().UTC()
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return Event{}, err
	}
	if len(payload) > maxEventSize {
		return Event{}, errors.New("event too large")
	}
	var header [8]byte
	binary.LittleEndian.PutUint32(header[:4], uint32(len(payload)))
	binary.LittleEndian.PutUint32(header[4:], crc32.ChecksumIEEE(payload))
	start, err := b.file.Seek(0, io.SeekCurrent)
	if err != nil {
		return Event{}, err
	}
	rollback := func() {
		_ = b.file.Truncate(start)
		_, _ = b.file.Seek(start, io.SeekStart)
	}
	if err = writeAll(b.file, header[:]); err != nil {
		rollback()
		return Event{}, err
	}
	if err = writeAll(b.file, payload); err != nil {
		rollback()
		return Event{}, err
	}
	if err = b.file.Sync(); err != nil {
		rollback()
		return Event{}, err
	}
	b.next++
	b.events = append(b.events, clone(event))
	for id, sub := range b.subscribers {
		if !sub.filter.matches(event) {
			continue
		}
		switch sub.overflow {
		case DropNewest:
			select {
			case sub.channel <- clone(event):
			default:
				sub.stats.Dropped++
			}
		case DropOldest:
			select {
			case sub.channel <- clone(event):
			default:
				select {
				case <-sub.channel:
					sub.stats.Dropped++
				default:
					{
					}
				}
				select {
				case sub.channel <- clone(event):
				default:
					sub.stats.Dropped++
				}
			}
		case Disconnect:
			select {
			case sub.channel <- clone(event):
			default:
				sub.stats.Disconnected = true
				sub.closed = true
				close(sub.channel)
				delete(b.subscribers, id)
			}
		}
	}
	return clone(event), nil
}

func writeAll(writer io.Writer, payload []byte) error {
	for len(payload) > 0 {
		written, err := writer.Write(payload)
		if err != nil {
			return err
		}
		if written == 0 {
			return io.ErrShortWrite
		}
		payload = payload[written:]
	}
	return nil
}

func (b *Bus) Subscribe(filter Filter, capacity int, overflow Overflow) Subscription {
	if capacity < 1 {
		capacity = 1
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextSub++
	sub := &subscription{id: b.nextSub, filter: filter, overflow: overflow, channel: make(chan Event, capacity)}
	b.subscribers[sub.id] = sub
	return Subscription{bus: b, id: sub.id, C: sub.channel}
}
func (b *Bus) Replay(from uint64, limit int) []Event {
	if limit <= 0 || limit > 10000 {
		limit = 1000
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	result := make([]Event, 0)
	if len(b.events) == 0 {
		return result
	}
	// Sequences are consecutive, so the start is an index, not a scan.
	start := 0
	if first := b.events[0].Sequence; from > first {
		d := from - first
		if d >= uint64(len(b.events)) {
			return result // past the newest event (and no int overflow for a huge from)
		}
		start = int(d)
	}
	for i := start; i < len(b.events) && len(result) < limit; i++ {
		result = append(result, clone(b.events[i]))
	}
	return result
}

// Compact drops events from before `before`, on disk and in memory, keeping
// sequence numbers as they were. The log holds notifications (what changed
// and when), not the owner's data, which lives in its own stores. The new
// log is written beside the old and swapped in only once it is on disk.
func (b *Bus) Compact(before time.Time) (dropped int, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	cut := 0
	for cut < len(b.events) && b.events[cut].At.Before(before) {
		cut++
	}
	// The newest event always stays: it carries the sequence number forward,
	// so a restart after a quiet week does not number from 1 again.
	if cut == len(b.events) {
		cut--
	}
	if cut <= 0 || b.path == "" {
		return 0, nil
	}
	keep := b.events[cut:]
	tmp := b.path + ".compact"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	w := bufio.NewWriter(out)
	for _, ev := range keep {
		payload, mErr := json.Marshal(ev)
		if mErr != nil {
			out.Close()
			_ = os.Remove(tmp)
			return 0, mErr
		}
		var header [8]byte
		binary.LittleEndian.PutUint32(header[:4], uint32(len(payload)))
		binary.LittleEndian.PutUint32(header[4:], crc32.ChecksumIEEE(payload))
		if _, err = w.Write(header[:]); err == nil {
			_, err = w.Write(payload)
		}
		if err != nil {
			out.Close()
			_ = os.Remove(tmp)
			return 0, err
		}
	}
	if err = w.Flush(); err == nil {
		err = out.Sync()
	}
	if cErr := out.Close(); err == nil {
		err = cErr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return 0, err
	}
	// Windows will not replace a file that is open: close, swap, reopen.
	if err = b.file.Close(); err != nil {
		_ = os.Remove(tmp)
		return 0, err
	}
	swapErr := secret.ReplaceFile(tmp, b.path)
	// b.file is closed now: every later Publish needs it back, so a reopen that
	// fails (a scanner briefly holding the new file) is tried again, not given
	// up on until the next restart.
	var file *os.File
	for attempt := 0; ; attempt++ {
		file, err = os.OpenFile(b.path, os.O_CREATE|os.O_RDWR, 0o600)
		if err == nil {
			if _, err = file.Seek(0, io.SeekEnd); err == nil {
				break
			}
			file.Close()
		}
		if attempt >= 100 {
			return 0, err
		}
		time.Sleep(20 * time.Millisecond)
	}
	b.file = file
	if swapErr != nil {
		_ = os.Remove(tmp)
		return 0, swapErr // the old log is still whole and in use
	}
	b.events = append([]Event(nil), keep...)
	return cut, nil
}
func (b *Bus) unsubscribe(id uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if sub := b.subscribers[id]; sub != nil && !sub.closed {
		sub.closed = true
		close(sub.channel)
		delete(b.subscribers, id)
	}
}
func (b *Bus) replayDisk() (int64, error) {
	reader := bufio.NewReader(b.file)
	var offset int64
	for {
		var header [8]byte
		_, err := io.ReadFull(reader, header[:])
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return offset, nil
		}
		if err != nil {
			return offset, err
		}
		length := binary.LittleEndian.Uint32(header[:4])
		if length > maxEventSize {
			return offset, ErrCorruptLog
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(reader, payload); errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return offset, nil
		} else if err != nil {
			return offset, err
		}
		if crc32.ChecksumIEEE(payload) != binary.LittleEndian.Uint32(header[4:]) {
			return offset, ErrCorruptLog
		}
		var event Event
		if json.Unmarshal(payload, &event) != nil {
			return offset, ErrCorruptLog
		}
		// A compacted log starts later than 1; after its first record the
		// numbers must still follow one another.
		if offset == 0 && event.Sequence > 0 {
			b.next = event.Sequence
		}
		if event.Sequence != b.next {
			return offset, ErrCorruptLog
		}
		b.events = append(b.events, event)
		b.next++
		offset += int64(8 + length)
	}
}
func clone(event Event) Event { event.Data = append(json.RawMessage(nil), event.Data...); return event }
