# Initial verification

Local environment: Go 1.23.2, Linux amd64.

- `gofmt -l .`: no unformatted Go files.
- `go vet ./...`: passed.
- `go test -race -cover ./...`: passed; ranking and HTTP handler packages each reported 100% statement coverage. The server entry point has no unit tests (0% reported coverage), so this is not 100% repository coverage.
- `go build -o /tmp/crypto-engine-build/api ./cmd/api`: passed.
- Started the compiled binary on loopback; verified health check and the Bitcoin-interest ranking response; sent SIGTERM and verified clean process exit.

Remote GitHub Actions execution has not been verified. No throughput claims are made. All catalog values are synthetic.
