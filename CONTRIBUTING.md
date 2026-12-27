# Contributing

This project follows the [umpty handbook](https://github.com/umpty/handbook). Read `process.md` there before the first change.

```sh
make check
```

runs the lint, tests and audit of CI. `make fmt` formats. A change is ready when `make check` passes.

## Requirements

- [Go](https://go.dev/dl/); the toolchain is pinned in `.go-version` and `make` fetches it
- make and `jq`
- A C compiler, which the race detector needs on Linux and Windows
- `make setup` installs the remaining tools into `.tools`

## Tests and measurements

The tests ask only servers that they start themselves, on this machine. Their hosts end in `.test`, which no name server knows, so a test that goes wrong reaches nobody. Never point one at the website of somebody else.

`go test ./internal/app -run xxx -bench . -benchtime 1x` checks 20,000 addresses without a limit on the pace. `go test ./internal/page -run xxx -fuzz . -fuzztime 1m` tries strange pages, and the packages `address`, `sheet` and `known` have a fuzz test too.
