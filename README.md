# portprobe

A fast, dependency-free Linux CLI for checking TCP ports on the local machine. It
reports connection status, elapsed time, and kernel TCP socket states. Checks are
intentionally limited to `127.0.0.1`; port ranges on remote hosts are not supported.

## Requirements

- Linux (including Arch Linux and Arch-based distributions)
- Go 1.23 or newer to build from source

## Build

```sh
go build -o portprobe .
```

## Usage

```sh
./portprobe -p 22,80,443
./portprobe --ports 8000-8010 --timeout 250ms
./portprobe -p 22,80 --json
```

Ports are comma-separated and may include inclusive ranges. Duplicate ports are
checked only once. The tool accepts up to 4096 unique ports per invocation and
checks them concurrently.

The table reports `open`, `closed`, or `timed_out`. `SOCKET STATES` lists Linux
kernel TCP states for sockets whose local port matches the requested port; `none`
means no matching socket was present in `/proc/net/tcp` or `/proc/net/tcp6`.
JSON output contains a `results` array with `port`, `status`, `latency_ms`, and
`socket_states` fields.

## Exit codes

- `0`: every requested port accepted a TCP connection
- `1`: at least one port was closed or timed out
- `2`: invalid arguments or an operational error

### ts readme file is ai generated bc i hate .md files