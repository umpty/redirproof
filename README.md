<img src=".github/logo.svg" width="72" height="72" alt="">

# redirproof

Tests after a website move whether every old address leads straight to the right new one.

Not released yet.

## Install and update

Linux and macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/umpty/install/main/install.sh | sh -s -- redirproof
```

Windows:

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/umpty/install/main/install.ps1))) -Name redirproof
```

Run the same command again to update. With Homebrew: `brew install umpty/tap/redirproof` and `brew upgrade`.

## Usage

```sh
redirproof
```

## Development

```sh
make check
```

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
