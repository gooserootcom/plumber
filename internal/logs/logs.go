// Package logs stores job logs on disk and fans out live lines to subscribers.
package logs

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

// Store appends job logs to files and publishes appended chunks.
type Store struct {
	dir string

	mu    sync.Mutex
	files map[int64]*os.File
	subs  map[int64]map[chan []byte]struct{}
	// Event bus for run/job status changes (used by the UI).
	events map[chan Event]struct{}
}

// Event announces a state change.
type Event struct {
	Type  string `json:"type"` // run | job | agent | queue
	RunID int64  `json:"run_id,omitempty"`
	JobID int64  `json:"job_id,omitempty"`
	Data  any    `json:"data,omitempty"`
}

// New creates a log store rooted at dir.
func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Store{dir: dir, files: map[int64]*os.File{}, subs: map[int64]map[chan []byte]struct{}{}, events: map[chan Event]struct{}{}}, nil
}

// Path returns the log file of a job.
func (s *Store) Path(jobID int64) string {
	return filepath.Join(s.dir, fmt.Sprintf("job-%d.log", jobID))
}

// Append writes data to the job log and publishes it. Returns the new size.
func (s *Store) Append(jobID int64, data []byte) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.files[jobID]
	if f == nil {
		var err error
		f, err = os.OpenFile(s.Path(jobID), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return 0, err
		}
		s.files[jobID] = f
	}
	if _, err := f.Write(data); err != nil {
		return 0, err
	}
	for ch := range s.subs[jobID] {
		cp := append([]byte(nil), data...)
		select {
		case ch <- cp:
		default: // slow subscriber: drop; it will resync from the file.
		}
	}
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}

// Size returns the current log size.
func (s *Store) Size(jobID int64) int64 {
	st, err := os.Stat(s.Path(jobID))
	if err != nil {
		return 0
	}
	return st.Size()
}

// Close finalises a job log and ends live subscriptions.
func (s *Store) Close(jobID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f := s.files[jobID]; f != nil {
		f.Close()
		delete(s.files, jobID)
	}
	for ch := range s.subs[jobID] {
		close(ch)
	}
	delete(s.subs, jobID)
}

// Reset truncates a job log (used when a job is retried).
func (s *Store) Reset(jobID int64) {
	s.Close(jobID)
	_ = os.Remove(s.Path(jobID))
}

// Read returns log bytes from offset.
func (s *Store) Read(jobID, offset int64) ([]byte, error) {
	f, err := os.Open(s.Path(jobID))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	return io.ReadAll(f)
}

// Subscribe returns a channel of appended chunks; call the cancel func when done.
// The channel is closed when the job log is closed.
func (s *Store) Subscribe(jobID int64) (<-chan []byte, func()) {
	ch := make(chan []byte, 256)
	s.mu.Lock()
	if s.subs[jobID] == nil {
		s.subs[jobID] = map[chan []byte]struct{}{}
	}
	s.subs[jobID][ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if m := s.subs[jobID]; m != nil {
			if _, ok := m[ch]; ok {
				delete(m, ch)
				close(ch)
			}
		}
	}
}

// Live reports whether a job log is still open for writing.
func (s *Store) Live(jobID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files[jobID] != nil
}

// Publish broadcasts a status event.
func (s *Store) Publish(e Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.events {
		select {
		case ch <- e:
		default:
		}
	}
}

// Events subscribes to status events.
func (s *Store) Events() (<-chan Event, func()) {
	ch := make(chan Event, 128)
	s.mu.Lock()
	s.events[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, ok := s.events[ch]; ok {
			delete(s.events, ch)
			close(ch)
		}
	}
}
