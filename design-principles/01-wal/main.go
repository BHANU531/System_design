package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"
)

const usage = "SET key value | GET key | DELETE key | SNAPSHOT | CRASH | EXIT"

func main() {
	dir := flag.String("dir", "wal-data", "dedicated directory for this store")
	every := flag.Uint64("every", 100, "snapshot after this many changes (0 for manual only)")
	flag.Parse()
	if err := run(*dir, *every); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(dir string, every uint64) error {
	s, err := openStore(dir)
	if err != nil {
		return err
	}
	defer s.log.Close()
	fmt.Printf("Snapshot through #%d. Replayed %d changes.\n", s.saved, s.seq-s.saved)
	fmt.Println(usage)
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		if !utf8.ValidString(in.Text()) {
			fmt.Println("Use UTF-8 text.")
			continue
		}
		args := strings.Fields(in.Text())
		if len(args) == 0 {
			continue
		}
		op := strings.ToUpper(args[0])
		switch {
		case op == "GET" && len(args) == 2:
			v, ok := s.data[args[1]]
			if ok {
				fmt.Println(v)
			} else {
				fmt.Println("(missing)")
			}
		case op == "SET" && len(args) >= 3, op == "DELETE" && len(args) == 2:
			if err := s.write(op, args[1], strings.Join(args[2:], " ")); err != nil {
				return err
			}
			fmt.Printf("OK #%d\n", s.seq)
			if every > 0 && s.seq-s.saved >= every {
				if err := s.checkpoint(); err != nil {
					return err
				}
				fmt.Printf("Automatic snapshot through #%d\n", s.saved)
			}
		case op == "SNAPSHOT" && len(args) == 1:
			if err := s.checkpoint(); err != nil {
				return err
			}
			fmt.Printf("Snapshot through #%d\n", s.saved)
		case op == "CRASH" && len(args) == 1:
			fmt.Println("Simulated crash. Restart with the same directory.")
			os.Exit(2) // deliberately skip deferred cleanup
		case op == "EXIT" && len(args) == 1:
			return nil
		default:
			fmt.Println(usage)
		}
	}
	return in.Err()
}
