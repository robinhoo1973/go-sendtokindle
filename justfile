# stk tasks

# Build the reference CLI.
build:
    go build -o dist/stk ./cmd/stk

# Vet + format check.
lint:
    go vet ./...
    test -z "$(gofmt -l .)" || (gofmt -l . && exit 1)

# Run tests.
test:
    go test ./...

# Tidy module deps. This package should stay dependency-free.
tidy:
    go mod tidy
