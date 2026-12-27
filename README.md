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

A map is a table with an old and a new address on each line, as a spreadsheet saves it. A page that is gone on purpose has 410. Every address is written out: a rule for many of them, such as `/blog/*`, is refused with its line number.

```csv
old,new
http://old.example.com/p/12,https://www.example.com/products/12
http://old.example.com/shoes,https://www.example.com/shoes
http://old.example.com/summer,410
```

```sh
redirproof check map.csv
```

```
ok            1,178
wrong             3
  line 13    http://old.example.com/p/12 goes to https://www.example.com/, expected https://www.example.com/products/12
  line 78    http://old.example.com/p/77 goes to https://www.example.com/, expected https://www.example.com/products/77
  line 302   http://old.example.com/p/301 goes to https://www.example.com/, expected https://www.example.com/products/301
chain             1
  line 1182  http://old.example.com/shop/a takes 2 redirects, at most 1 is allowed: https://old.example.com/shop/a, https://www.example.com/products/9
temporary         1
  line 1183  http://old.example.com/shoes answers 302, expected 301 or 308; leads to https://www.example.com/shoes, which calls https://www.example.com/products/1 the original
soft-404          1
  line 1184  http://old.example.com/sizes leads to https://www.example.com/sizes, which answers 200 and calls itself "Page not found | Shop"
note: looked at each address as the map has it, as redirproof/0.1.0 (+https://github.com/umpty/redirproof), without cookies and without a language: --also looks in other ways, such as that of Googlebot
5 of 1,184 addresses are not right, 1 of 1,184 addresses could not be judged
```

An address is right when one permanent redirect leads to the new address, and that answers 200 with a page that is really there. So it reads the page at the end too, and finds:

- error pages, robot checks and closed sites that answer 200. It asks for an address that does not exist in each part of the new site, to know what that looks like
- one page under many addresses, such as the start page in place of what is gone, also when a number, a date or a list of products in it is new each time
- addresses that `robots.txt` closes: a search engine that may not ask for an old address never finds out that it moved
- `noindex`, a canonical address that points elsewhere, and a page that sends its visitors on

What it takes for an error page is a doubt, and somebody has to look. A title says little: on some sites every page has the same one. So when pages share a title and a headline and differ in their text, it asks for some of them a second time, 60 at most. A page that is as different from itself as from the others is one page with a list or a counter in it, and that is a doubt. A page that stays what it was is one of its own.

When the text of three pages or more is mostly the same too, that is a doubt as well, except for the languages and versions of one page and for pages that name their address in the headline. Such pages get one line together, and `--allow same-page` lets them through. What passes although it looks like another page is counted in a note.

Three things are not noticed. It compares addresses with the map, and cannot tell whether the page there is what a visitor of the old one looked for. JavaScript is never run: a page that is empty without it is reported, but one that sends its visitors on with it is not. And a page that says in its own words that a product is gone, on a site whose error page looks different, passes for a page, also when its headline is `Item 37`.

`redirproof help check` lists every kind of finding and every option. A server for tests usually keeps search engines out: `--allow noindex --allow robots` lets that through and counts it.

Before the move, with the real names on a server that is not public yet:

```sh
redirproof check map.csv --connect old.example.com:80=127.0.0.1:8080 --connect www.example.com:443=127.0.0.1:8443 --ca staging.pem
```

Only the place changes. The server sees the same requests, and its certificate has to be for the real name. `--ca` names the certificate that signed it, when that is your own. A host without `--connect` is asked at its public address, and the report says so.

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

`--known` takes a sitemap, an access log in the usual format of Apache and nginx, or a list with one address on each line, also packed with gzip. A table, an index of sitemaps and a log in another format, such as that of IIS, CloudFront or a load balancer, are refused. What is not in the map is reported as `lost`, the most asked for first. Those addresses are not asked for. Of an access log only the path is used. Names, numbers, referrers and values in queries are dropped, and parts of a path that look like a mail address or a token are written as `***`.

### In a script

The notes that limit the verdict are always printed, also with `--quiet`: as whom the site was asked, what was guessed or not read to its end, and answers of an earlier run.

The exit code is 0 when every address was looked at and is right, 1 when something is wrong, 2 for a map or an option that cannot be used, and 3 when nothing is certainly wrong but not everything could be judged.

`--json` prints an object on each line: `address` for every look, `known` for an address that the map forgets, `note` for what was left out or read in another way, and `summary` at the end, with `result` as `ok`, `faulty` or `unsettled`. `--csv` prints a table for a spreadsheet, and the notes on standard error. [docs/output.md](docs/output.md) names every field.

A large map takes a while: 20,000 addresses at five requests a second take about two hours and twenty minutes. With `--resume run.state` the answers are kept in that file until everything was seen, so the same command goes on after an interruption. Answers older than a day are asked for again, and so is everything that was not right, because it can be repaired by now. One run at a time can use the file.

### What it does to a server

- Five requests a second for all hosts together, evenly spaced, unless `--rate` says otherwise.
- A server that answers 429, or 503 with `Retry-After`, gets the rest it asks for, under all its names. When that is longer than `--max-wait`, it is not asked again. A later run with the same `--resume` file keeps to it too.
- After errors or refusals it goes slower, says so on standard error with the time that is left, and tries the old pace again when the server answers well for a while. The next line about it comes when it is four times slower than that, and one at the end says how long the run took.
- Only GET, without cookies, and only to hosts in the map, with or without `www`, and those that `--host` names. Other redirects are reported and not followed.
- An address inside a private network is not asked unless `--connect` names it.
- It asks for `robots.txt`, for a few addresses with `redirproof-` and random letters in their name, and for up to 60 pages a second time.
- It calls itself redirproof, with its version and address, or what `--agent` says. It speaks HTTP/1.1, connects directly and does not use a proxy.

## Development

```sh
make check
```

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
