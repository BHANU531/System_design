package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// This lab has one writer. The command loop stops on any storage error.
type store struct {
	dir   string
	log   *os.File
	data  map[string]string
	seq   uint64 // last operation applied to the map
	saved uint64 // last operation included in the snapshot
}

type record struct {
	Seq   uint64 `json:"seq"`
	Op    string `json:"op"`
	Key   string `json:"key"`
	Value string `json:"value,omitempty"`
}

type snapshot struct {
	Seq  uint64            `json:"seq"`
	Data map[string]string `json:"data"`
}

func openStore(dir string) (*store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "wal.jsonl"), os.O_CREATE|os.O_APPEND|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("cannot lock WAL (another session open?): %w", err)
	}
	s := &store{dir: dir, log: f, data: make(map[string]string)}
	if err := s.recover(); err != nil {
		f.Close()
		return nil, err
	}
	return s, nil
}

// The same operation changes the map during normal writes and recovery.
func (s *store) apply(r record) {
	if r.Op == "SET" {
		s.data[r.Key] = r.Value
	} else {
		delete(s.data, r.Key)
	}
	s.seq = r.Seq
}

func (s *store) write(op, key, value string) error {
	r := record{s.seq + 1, op, key, value}
	// Encode appends a newline, marking the end of a complete record.
	if err := json.NewEncoder(s.log).Encode(r); err != nil {
		return err
	}
	if err := s.log.Sync(); err != nil {
		return err
	}
	s.apply(r)
	return nil // only now can the caller report success
}

func (s *store) recover() error {
	b, err := os.ReadFile(filepath.Join(s.dir, "snapshot.json"))
	if err == nil {
		var snap snapshot
		if err := json.Unmarshal(b, &snap); err != nil {
			return fmt.Errorf("bad snapshot: %w", err)
		}
		if snap.Data == nil || snap.Seq == 0 {
			return fmt.Errorf("incomplete snapshot")
		}
		s.data, s.seq, s.saved = snap.Data, snap.Seq, snap.Seq
	} else if !os.IsNotExist(err) {
		return err
	}

	reader := bufio.NewReader(s.log)
	var offset int64
	for {
		line, err := reader.ReadBytes('\n')
		if err == io.EOF {
			// A crash can leave an incomplete last line. Remove it before appending.
			if len(line) > 0 {
				return s.log.Truncate(offset)
			}
			return nil
		}
		if err != nil {
			return err
		}
		var r record
		if err := json.Unmarshal(line, &r); err != nil {
			return fmt.Errorf("bad WAL at byte %d: %w", offset, err)
		}
		if r.Seq == 0 || r.Key == "" || (r.Op != "SET" && r.Op != "DELETE") {
			return fmt.Errorf("invalid WAL record at byte %d", offset)
		}
		offset += int64(len(line))
		// A crash after snapshot publication can leave already-saved records.
		if r.Seq <= s.saved {
			continue
		}
		if r.Seq != s.seq+1 {
			return fmt.Errorf("expected record %d, found %d", s.seq+1, r.Seq)
		}
		s.apply(r)
	}
}

// Writes pause while the snapshot is made, so all records are covered.
func (s *store) checkpoint() error {
	if s.saved == s.seq {
		return nil
	}
	tmp, err := os.CreateTemp(s.dir, "snapshot-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(snapshot{s.seq, s.data})
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}

	// Publish and sync the snapshot before discarding any WAL.
	if err := os.Rename(tmp.Name(), filepath.Join(s.dir, "snapshot.json")); err != nil {
		return err
	}
	dir, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return err
	}
	if err := s.log.Truncate(0); err != nil {
		return err
	}
	if err := s.log.Sync(); err != nil {
		return err
	}
	s.saved = s.seq
	return nil
}
