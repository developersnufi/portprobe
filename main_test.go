package main

import (
	"bytes"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParsePorts(t *testing.T) {
	got, err := parsePorts("22, 80,80,8000-8002")
	if err != nil {
		t.Fatal(err)
	}
	want := []int{22, 80, 8000, 8001, 8002}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestParsePortsRejectsInvalidInput(t *testing.T) {
	for _, input := range []string{"", "0", "65536", "80,", "5-3", "1-2-3"} {
		if _, err := parsePorts(input); err == nil {
			t.Errorf("parsePorts(%q) succeeded, want an error", input)
		}
	}
}

func TestParseSocketStates(t *testing.T) {
	input := "  sl  local_address rem_address   st\n" +
		"   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000 0 0 1\n" +
		"   1: 00000000000000000000000001000000:1F90 00000000000000000000000000000000:0000 01 00000000:00000000 00:00000000 00000000 0 0 2\n"
	states := make(map[int]map[string]struct{})
	if err := parseSocketStates(strings.NewReader(input), states); err != nil {
		t.Fatal(err)
	}
	if _, ok := states[8080]["LISTEN"]; !ok {
		t.Fatalf("expected LISTEN for port 8080, got %v", states[8080])
	}
	if _, ok := states[8080]["ESTABLISHED"]; !ok {
		t.Fatalf("expected ESTABLISHED for port 8080, got %v", states[8080])
	}
}

func TestProbePortOpenAndClosed(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	openPort := listener.Addr().(*net.TCPAddr).Port
	if got := probePort(openPort, time.Second); got.Status != "open" {
		t.Fatalf("open port status = %q, want open", got.Status)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	got := probePort(openPort, time.Second)
	if got.Status != "closed" {
		t.Fatalf("closed port status = %q (error: %v), want closed", got.Status, got.Error)
	}
}

func TestRunExitCodes(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	openPort := listener.Addr().(*net.TCPAddr).Port

	var stdout, stderr bytes.Buffer
	if code := run([]string{"-p", strconv.Itoa(openPort), "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("open port exit code = %d, want 0 (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"status":"open"`) {
		t.Fatalf("JSON output does not report open status: %s", stdout.String())
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"-p", strconv.Itoa(openPort)}, &stdout, &stderr); code != 1 {
		t.Fatalf("closed port exit code = %d, want 1 (stderr: %s)", code, stderr.String())
	}
	if code := run([]string{"-p", "0"}, &stdout, &stderr); code != 2 {
		t.Fatalf("invalid input exit code = %d, want 2", code)
	}
}
