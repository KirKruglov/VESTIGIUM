# Contributing

Thanks for your interest in VESTIGIUM.

## License and sign-off

Contributions are accepted under the [Apache License, Version 2.0](LICENSE),
section 5. There is no CLA — you keep the copyright to your work.

Every commit must carry a `Signed-off-by` line certifying the
[Developer Certificate of Origin](https://developercertificate.org/):

```sh
git commit -s -m "fix: ..."
```

## Commits

Commit messages are in English and follow
[Conventional Commits](https://www.conventionalcommits.org/).

## Branching

Branch off `staging` and open the pull request back into `staging`.
The full branching model is in [docs/development.md](docs/development.md).

## Before you open a pull request

```sh
go build ./...
go test ./...
go vet ./...
golangci-lint run ./...
gofmt -l .
```

Build, test and lint requirements are described in
[docs/development.md](docs/development.md). How the code is laid out is in
[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).
