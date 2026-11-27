package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	maxPorts   = 4096
	maxWorkers = 128
)

type portResult struct {
	Port         int      `json:"port"`
	Status       string   `json:"status"`
	LatencyMS    float64  `json:"latency_ms"`
	SocketStates []string `json:"socket_states"`
	Error        string   `json:"error,omitempty"`
}

type report struct {
	Results []portResult `json:"results"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("portprobe", flag.ContinueOnError)
	flags.SetOutput(stderr)

	var portsFlag string
	flags.StringVar(&portsFlag, "p", "", "Ports to check (for example: 22,80,8000-8010)")
	flags.StringVar(&portsFlag, "ports", "", "Ports to check (for example: 22,80,8000-8010)")
	timeout := flags.Duration("timeout", 500*time.Millisecond, "Connection timeout per port")
	jsonOutput := flags.Bool("json", false, "Write results as JSON")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: portprobe -p PORTS [--timeout DURATION] [--json]")
		fmt.Fprintln(stderr, "\nChecks TCP ports on this machine's IPv4 loopback interface (127.0.0.1).")
		flags.PrintDefaults()
	}

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "portprobe: positional arguments are not supported")
		return 2
	}
	if portsFlag == "" {
		fmt.Fprintln(stderr, "portprobe: -p is required")
		flags.Usage()
		return 2
	}
	if *timeout <= 0 {
		fmt.Fprintln(stderr, "portprobe: timeout must be greater than zero")
		return 2
	}

	ports, err := parsePorts(portsFlag)
	if err != nil {
		fmt.Fprintf(stderr, "portprobe: %v\n", err)
		return 2
	}

	results := probePorts(ports, *timeout)
	socketStates, err := readSocketStates("/proc/net/tcp", "/proc/net/tcp6")
	if err != nil {
		fmt.Fprintf(stderr, "portprobe: cannot read local TCP socket states: %v\n", err)
		return 2
	}
	for i := range results {
		results[i].SocketStates = socketStates[results[i].Port]
		if results[i].SocketStates == nil {
			results[i].SocketStates = []string{}
		}
	}

	if *jsonOutput {
		if err := json.NewEncoder(stdout).Encode(report{Results: results}); err != nil {
			fmt.Fprintf(stderr, "portprobe: cannot write JSON output: %v\n", err)
			return 2
		}
	} else {
		printTable(stdout, results)
	}

	exitCode := 0
	for _, result := range results {
		switch result.Status {
		case "open":
		case "closed", "timed_out":
			exitCode = 1
		default:
			fmt.Fprintf(stderr, "portprobe: port %d: %s\n", result.Port, result.Error)
			exitCode = 2
		}
	}
	return exitCode
}

func parsePorts(input string) ([]int, error) {
	parts := strings.Split(input, ",")
	ports := make([]int, 0, len(parts))
	seen := make(map[int]struct{})

	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, errors.New("port list contains an empty entry")
		}

		bounds := strings.Split(part, "-")
		if len(bounds) > 2 {
			return nil, fmt.Errorf("invalid port range %q", part)
		}
		start, err := parsePortNumber(bounds[0])
		if err != nil {
			return nil, err
		}
		end := start
		if len(bounds) == 2 {
			end, err = parsePortNumber(bounds[1])
			if err != nil {
				return nil, err
			}
			if end < start {
				return nil, fmt.Errorf("range %q ends before it starts", part)
			}
		}

		for port := start; port <= end; port++ {
			if _, exists := seen[port]; exists {
				continue
			}
			if len(ports) == maxPorts {
				return nil, fmt.Errorf("port list exceeds the limit of %d unique ports", maxPorts)
			}
			seen[port] = struct{}{}
			ports = append(ports, port)
		}
	}

	return ports, nil
}

func parsePortNumber(value string) (int, error) {
	port, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("invalid port %q: ports must be between 1 and 65535", value)
	}
	return port, nil
}

func probePorts(ports []int, timeout time.Duration) []portResult {
	results := make([]portResult, len(ports))
	type job struct {
		index int
		port  int
	}

	workers := min(len(ports), maxWorkers)
	jobs := make(chan job)
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for item := range jobs {
				results[item.index] = probePort(item.port, timeout)
			}
		}()
	}
	for index, port := range ports {
		jobs <- job{index: index, port: port}
	}
	close(jobs)
	wg.Wait()
	return results
}

func probePort(port int, timeout time.Duration) portResult {
	start := time.Now()
	connection, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), timeout)
	result := portResult{
		Port:      port,
		LatencyMS: float64(time.Since(start)) / float64(time.Millisecond),
	}
	if err == nil {
		_ = connection.Close()
		result.Status = "open"
		return result
	}

	var opError *net.OpError
	if errors.As(err, &opError) && errors.Is(opError.Err, syscall.ECONNREFUSED) {
		result.Status = "closed"
		return result
	}
	var netError net.Error
	if errors.As(err, &netError) && netError.Timeout() {
		result.Status = "timed_out"
		return result
	}

	result.Status = "error"
	result.Error = err.Error()
	return result
}

func readSocketStates(paths ...string) (map[int][]string, error) {
	states := make(map[int]map[string]struct{})
	for _, path := range paths {
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		err = parseSocketStates(file, states)
		closeErr := file.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("%s: %w", path, closeErr)
		}
	}

	result := make(map[int][]string, len(states))
	for port, portStates := range states {
		for state := range portStates {
			result[port] = append(result[port], state)
		}
		sort.Strings(result[port])
	}
	return result, nil
}

func parseSocketStates(reader io.Reader, states map[int]map[string]struct{}) error {
	scanner := bufio.NewScanner(reader)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		if lineNumber == 1 {
			continue
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 {
			return fmt.Errorf("malformed socket entry on line %d", lineNumber)
		}
		endpoint := strings.LastIndexByte(fields[1], ':')
		if endpoint < 0 {
			return fmt.Errorf("malformed local address on line %d", lineNumber)
		}
		portValue, err := strconv.ParseUint(fields[1][endpoint+1:], 16, 16)
		if err != nil {
			return fmt.Errorf("malformed local port on line %d: %w", lineNumber, err)
		}
		state, ok := tcpStateNames[strings.ToUpper(fields[3])]
		if !ok {
			state = "UNKNOWN"
		}
		port := int(portValue)
		if states[port] == nil {
			states[port] = make(map[string]struct{})
		}
		states[port][state] = struct{}{}
	}
	return scanner.Err()
}

var tcpStateNames = map[string]string{
	"01": "ESTABLISHED",
	"02": "SYN_SENT",
	"03": "SYN_RECV",
	"04": "FIN_WAIT1",
	"05": "FIN_WAIT2",
	"06": "TIME_WAIT",
	"07": "CLOSE",
	"08": "CLOSE_WAIT",
	"09": "LAST_ACK",
	"0A": "LISTEN",
	"0B": "CLOSING",
	"0C": "NEW_SYN_RECV",
}

func printTable(writer io.Writer, results []portResult) {
	fmt.Fprintln(writer, "PORT   STATUS      LATENCY    SOCKET STATES")
	for _, result := range results {
		states := "none"
		if len(result.SocketStates) > 0 {
			states = strings.Join(result.SocketStates, ",")
		}
		fmt.Fprintf(writer, "%-6d %-11s %-10s %s\n",
			result.Port, result.Status, time.Duration(result.LatencyMS*float64(time.Millisecond)).String(), states)
	}
}
