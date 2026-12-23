package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func start(t *testing.T, dir string) *store {
	t.Helper()
	s, err := openStore(dir)
	check(t, err)
	t.Cleanup(func() { s.log.Close() })
	return s
}

func TestProcessCrash(t *testing.T) {
	// Run the CLI in a child so CRASH really terminates its process.
	if dir := os.Getenv("WAL_TEST_CHILD_DIR"); dir != "" {
		check(t, run(dir, 2))
		t.Fatal("CRASH did not exit")
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessCrash$")
	cmd.Env = append(os.Environ(), "WAL_TEST_CHILD_DIR="+dir)
	// Two writes trigger an automatic snapshot. The third needs WAL replay.
	cmd.Stdin = strings.NewReader("SET Bhanu 100\nSET Ravi 200\nSET Bhanu 500\nCRASH\n")
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(string(output), "OK #3\nSimulated crash") {
		t.Fatalf("unexpected exit %v, output %s", err, output)
	}
	s := start(t, dir)
	if s.saved != 2 || s.seq != 3 || s.data["Bhanu"] != "500" || s.data["Ravi"] != "200" {
		t.Fatalf("recovery failed: %+v", s)
	}
}

func TestReplayInOrderAndDelete(t *testing.T) {
	dir := t.TempDir()
	s := start(t, dir)
	check(t, s.write("SET", "name", "first"))
	check(t, s.write("SET", "name", "second"))
	check(t, s.write("SET", "other", "third"))
	check(t, s.write("DELETE", "other", ""))
	check(t, s.log.Close())
	next := start(t, dir)
	if next.seq != 4 || len(next.data) != 1 || next.data["name"] != "second" {
		t.Fatal(next.data)
	}
}

func TestIncompleteTailThenNewWrites(t *testing.T) {
	dir := t.TempDir()
	s := start(t, dir)
	check(t, s.write("SET", "a", "one"))
	_, err := s.log.WriteString(`{"seq":2,"op":"SE`)
	check(t, err)
	check(t, s.log.Close())
	next := start(t, dir)
	check(t, next.write("SET", "b", "two"))
	check(t, next.log.Close())
	last := start(t, dir)
	if last.seq != 2 || last.data["a"] != "one" || last.data["b"] != "two" {
		t.Fatal(last.data)
	}
}

func TestCheckpointAndOldLog(t *testing.T) {
	dir := t.TempDir()
	s := start(t, dir)
	check(t, s.write("SET", "key", "old"))
	check(t, s.write("SET", "key", "latest"))
	path := s.log.Name()
	old, err := os.ReadFile(path)
	check(t, err)
	check(t, s.checkpoint())
	info, err := s.log.Stat()
	check(t, err)
	if info.Size() != 0 {
		t.Fatal("checkpoint left covered records in WAL")
	}
	check(t, s.log.Close())
	// Simulate a crash between publishing a snapshot and clearing the WAL.
	check(t, os.WriteFile(path, old, 0600))
	next := start(t, dir)
	if next.saved != 2 || next.seq != 2 || next.data["key"] != "latest" {
		t.Fatal(next.data)
	}
	check(t, next.write("DELETE", "key", ""))
	check(t, next.log.Close())
	last := start(t, dir)
	if _, ok := last.data["key"]; ok {
		t.Fatal("deleted key returned")
	}
}

func TestRejectBrokenRecords(t *testing.T) {
	for _, line := range []string{"bad json", `{"seq":2,"op":"SET","key":"a","value":"b"}`, `{"seq":1,"op":"UNKNOWN","key":"a"}`} {
		dir := t.TempDir()
		check(t, os.WriteFile(filepath.Join(dir, "wal.jsonl"), []byte(line+"\n"), 0600))
		if s, err := openStore(dir); err == nil {
			s.log.Close()
			t.Fatalf("accepted %s", line)
		}
	}
}

func TestSingleWriterAndFailedAppend(t *testing.T) {
	dir := t.TempDir()
	s := start(t, dir)
	if second, err := openStore(dir); err == nil {
		second.log.Close()
		t.Fatal("second writer admitted")
	}
	check(t, s.log.Close())
	if s.write("SET", "a", "one") == nil || len(s.data) != 0 {
		t.Fatal("failed append changed memory")
	}
}
