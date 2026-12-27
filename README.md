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

A map is a table with an old and a new address on each line, as a spreadsheet saves it:

```csv
old,new
http://old.example.com/shop/a,https://www.example.com/a
http://old.example.com/p/9,https://www.example.com/products/9
http://old.example.com/summer,410
```

```sh
redirproof check map.csv
```

```
ok            1,153
wrong             4
  line 52    http://old.example.com/p/9 goes to https://www.example.com/, expected https://www.example.com/products/9
  ...
chain            31
  line 12    http://old.example.com/shop/a takes 2 redirects, at most 1 is allowed: https://old.example.com/shop/a, https://www.example.com/a
  ...
35 of 1,188 addresses are not right
```

An address is right when one permanent redirect leads to the new address, and that answers 200 with a page that is really there. So it reads the page at the end too, and finds:

- error pages, robot checks and closed sites that answer 200. It asks for an address that does not exist in each part of the new site, to know what that looks like
- one page under many addresses, such as the start page for everything
- addresses that `robots.txt` closes: a search engine that may not ask for an old address never finds out that it moved
- `noindex`, a canonical address that points elsewhere, and a page that sends its visitors on

JavaScript is never run. A page that is empty without it is reported, and a page that sends its visitors on with it is not noticed.

`redirproof help check` lists every kind of finding and every option. A server for tests usually keeps search engines out: `--allow noindex --allow robots` lets that through and counts it.

Before the move, with the real names on a server that is not public yet:

```sh
redirproof check map.csv --connect old.example.com=127.0.0.1:8443 --connect www.example.com=127.0.0.1:8443 --ca staging.pem
```

When that server asks for a password, write it into a file that only you can read, with `--login`:

```
https://www.example.com name:password
```

The password goes to that site only, never to another host, and never from https to http.

### Other visitors and other spellings

Each address is looked at as the map has it, by a visitor without cookies and without a language. `--also` looks again in another way, and each way costs as many requests again:

```sh
redirproof check map.csv --also scheme --also www --also slash --also query --also crawler --also language=nl
```

`crawler` and `browser` call themselves Googlebot and Chrome. A firewall that checks who Google is refuses the first, which is then reported as not seen.

### Addresses that the map forgets

```sh
redirproof check map.csv --known sitemap.xml --known access.log --ignore '*.css' --ignore '/assets/*'
```

`--known` takes a sitemap, an access log in the usual format of Apache and nginx, or a list with one address on each line, also packed with gzip. What is not in the map is reported as `lost`, the most asked for first. Those addresses are not asked for. Of an access log only the path is used. Names, numbers, referrers and queries are dropped, and parts of a path that look like a mail address or a token are written as `***`.

### In a script

The exit code is 0 when every address was looked at and is right, 1 when something is wrong, 2 for a map or an option that cannot be used, and 3 when nothing is certainly wrong but not everything could be judged.

`--json` prints an object on each line: `address` for every look, `known` for an address that the map forgets, `note` for what was left out or read in another way, and `summary` at the end, with `result` as `ok`, `faulty` or `unsettled`. `--csv` prints a table for a spreadsheet, and the notes on standard error. [docs/output.md](docs/output.md) names every field.

A large map takes a while: 20,000 addresses at five requests a second take about two hours and twenty minutes. With `--resume run.state` the answers are kept in that file until everything was seen, so the same command goes on after an interruption. Answers older than a day are asked for again.

### What it does to a server

- Five requests a second for all hosts together, evenly spaced, unless `--rate` says otherwise.
- A server that answers 429, or 503 with `Retry-After`, gets the rest it asks for. When that is longer than `--max-wait`, it is not asked again.
- Only GET, without cookies, and only to hosts in the map, with or without `www`, and those that `--host` names. Other redirects are reported and not followed.
- An address inside a private network is not asked unless `--connect` names it.

## Development

```sh
make check
```

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
