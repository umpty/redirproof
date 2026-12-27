# Brief

| Field | Value |
|---|---|
| Size | tool |
| Blueprint | [cli.md](https://github.com/umpty/handbook/blob/main/blueprints/cli.md), and [security-tool.md](https://github.com/umpty/handbook/blob/main/blueprints/security-tool.md) for scope and load |
| Stack | go |
| Owner | ssl |

## Problem

A website moves to another domain or gets another structure, and every old address has to lead to the right new one. Search engines take a move only for what it is when one permanent redirect leads straight to a page that exists, that may be indexed and that names itself as the original. Nobody clicks through 5,000 addresses, and the usual checks ask "does it answer", which the home page, an error page with status 200 and a page that blocks robots all do.

## Users

Developers, administrators and search engine specialists who move a site. They have a table with old and new addresses, often from a spreadsheet, and a server that is not public yet. They know what a redirect is.

## Prior art

The tools that were used ran in a container against one server of our own with 17 old addresses, 15 of them wrong in a way that costs visitors or a place in the search results, and with a map of 400 good ones to see the load. Of the 15, redirmap lets 11 pass, site-migration-toolkit 10 and redirect-test 9. redirproof names all 15, 9 as a fault and 6 as a doubt that gives exit code 3.

| Tool | Used or read | Gets right | Gets wrong | We take |
|---|---|---|---|---|
| [redirmap](https://github.com/mcanotsay/redirmap) 0.1.0 | Used | The same job: a map, each hop, chains, temporary ones, a staging host, a clear report | Passed error pages with status 200, a robot check, `noindex`, a canonical address that points back, a page that sends on, another slash and another order of the query. Sent 801 requests within a second. Called a 429 a missing redirect. Sent the password of `--header` to the other host that a redirect named. `--host` changes the host name in the request, so rules by host name are not tested | One line per kind of fault |
| [site-migration-toolkit](https://github.com/Bless4x/site-migration-toolkit), of December 2026 | Used | One request after another with a pause, waits as `Retry-After` says, 410 in the map | Passed the same wrong pages. Ends with exit code 0 when rows fail. No way to look at a server that is not public yet. One connection at a time and no way to choose the pace | 410 and 404 in the map |
| [redirect-test](https://www.npmjs.com/package/redirect-test) 1.1.2 | Used | Writes a table | Looks at the first answer only and never at the page behind it, so a target that is dead passes. Ends with 0 when rows fail. Paths of one host only | |
| [Hurl](https://hurl.dev) 8 | Read, its manual | Can state every hop exactly | One written test per address | |
| [lychee](https://github.com/lycheeverse/lychee) 0.24 | Read, its manual | Very fast for dead links | Asks whether something answers, not whether it is the right page | |
| Screaming Frog SEO Spider | Read, its manual | Complete reports, lists of addresses | Paid above 500 addresses, and a desktop program | |

## What makes this one worth using

1. It says that all is right only when it is. It reads the page at the end: error pages with status 200, robot checks, `noindex`, `robots.txt`, a canonical address elsewhere, a refresh to elsewhere, one page under many addresses. What it could not judge, or did not look at, is named and gives an exit code of its own.
2. It is polite without being told to: five requests a second for the whole run, no bursts, and a server that asks to wait is not asked again before that.
3. It tests a server that is not public yet under its real names, so that rules by host name, certificates and the way from http to https are tested as they will be.

## Stack

Go: a network tool that ships as one binary, with HTTP and TLS in the standard library ([stack.md](https://github.com/umpty/handbook/blob/main/stack.md), step 3). `golang.org/x/net` and `golang.org/x/text` read HTML as a browser does, names of hosts with other letters, and old encodings.

## Scope

`redirproof check map.csv`:

- A map from a spreadsheet or an export: commas, semicolons or tabs, UTF-8, UTF-16 or Windows-1252, with or without names above the columns. 410 and 404 for what is gone on purpose.
- Every old address hop by hop, compared with the map. The kinds of findings are in `redirproof help check`.
- `--connect` for a server that is not public yet, `--ca` for its certificate, and a password for it from a file.
- `--also` for other spellings of the old addresses and for other visitors.
- `--known` for addresses in a sitemap, a list or an access log that the map forgets.
- Text, JSON lines and CSV. An interrupted run can go on.

## Non goals

- Finding addresses by crawling, writing rules for a server, measuring places in search results.
- Running pages. A redirect made by JavaScript is not seen, and neither is a page that only exists after JavaScript ran.
- Dates in `unavailable_after`, and rules for the robots of other search engines than Google and Bing.
- Judging whether the map itself is a good one, beyond a note when many old addresses share a new one.

## Updates

One command installs and updates it, with the umpty installer or Homebrew. Nothing is stored between runs but the file of `--resume`, which belongs to one interrupted run and names its version: another version refuses it and starts anew only when the file is removed.

## Budgets

| Budget | Target | Measured by |
|---|---|---|
| Requests in any one second | never more than `--rate` | `TestSpacesRequests`, `TestCountsWhatTheLibrarySendsAgain`, and a server that counts: 967 at `--rate 1000`, 20 at `--rate 20` |
| Own time per address, with a server in the same process | under 1 ms | `BenchmarkCheck`: 0.04 ms on an Apple M4 Max, median of 3 runs with 20,000 addresses |
| Memory with 20,000 addresses | under 200 MB | The program itself with a server in a container: 132 MB |
| Start, `--version` | under 50 ms | By hand, median of 9 runs: 10 ms |

## Entry points

| Input | Defended against |
|---|---|
| Arguments | Parsed into types before anything is asked. A password in an address is refused and never repeated |
| The map | At most 64 MB. A line that cannot be used stops the run before the first request, with its number. Characters that cannot be seen are refused. The same old address with two new ones is refused |
| Files of `--known` | Read line by line: 300,000 addresses of a sitemap take 1.6 s and 244 MB, and 1,000,000 lines of a packed log 1.2 s and 21 MB. No entity of XML is followed. At most 2,000,000 different addresses. Of an access log only the path is kept, and nothing that says who asked. Those addresses are never asked for, because a log also holds `/logout` and `/delete` |
| The file of `--login` | Refused when others can read it. An error never repeats what is in it. A login goes to one scheme, host and port |
| The file of `--resume` | Readable by the owner only, and locked for one run. Another file under that name is left as it is. It holds addresses and what was seen, and no password |
| Redirects | Followed only to hosts of the map, with or without `www`, and those of `--host`. At most ten. Never with a password for another host |
| Places in the network | An address inside a private network is never connected to unless `--connect` names it. It is checked after the name was looked up, on the connection itself |
| Answers | At most 4 MB of a page or another file and 1 MB of headers, 30 seconds, also when they are compressed. Nothing in a page is run or loaded |
| Text of a server in the output | What cannot be seen is written out. A value in a query that is not in the map becomes `***` |

It only sends GET, without cookies, so it changes nothing on a server that keeps to the rules of HTTP. HEAD is not used, because servers answer it differently.

## Choices

- **One pace for all hosts together.** The old and the new site are often one machine, and nothing in an address tells.
- **The turn is taken on the open connection.** The HTTP library of Go sends a request again by itself when a connection was closed meanwhile, and connections can open late and all at once. So each request waits for its turn right before it leaves. It queues before the connection is opened too, because servers close a connection on which nothing arrives.
- **HTTP/1.1 only.** With HTTP/2 the requests to one host share a connection, and one that has to be held back would take the others along.
- **Faults and doubts are apart.** Exit code 1 is for what is certainly wrong, 3 for what could not be judged. A doubt never ends in 0.
- **A slash at the end counts.** Most servers send `/a` on to `/a/`, so a map that differs gives a chain for somebody.
- **Only GET, and one name.** It calls itself redirproof. Calling itself Googlebot or Chrome is what `--also` is for, because some servers refuse a false Googlebot, and because a server may know who asks.
- **A page is compared with an error page of the same site.** Words such as "not found" help, but every site has its own. So an address that cannot exist is asked for beside the new ones, before and after the run.
- **A page that changes is compared by what stays.** Numbers, dates, tokens and the words of the asked address are left out, and pages with one title and one headline are compared as a whole. A title that is also on the page of a real error and on the start page says nothing. When only numbers differ and the headline names the address, the page passes and is counted in a note.
- **What limits the verdict is never hidden.** `--quiet` leaves out what is good and what is only useful to know, and no more.
- **A slash is no reason to stop.** An address that differs by a slash is a finding, and the page behind it is read all the same. An allowed kind never hides another one.
- **What differs between visitors is said, not guessed.** Without `--also` the report says in which ways nobody looked. A redirect that names the visitor in `Vary` is a doubt until somebody did.
- **`robots.txt` counts for old addresses too.** A closed one hides the redirect itself.
- **A map with one bad line is refused as a whole**, before the first request: a line that is skipped is an address that nobody looks at.

## Deviations

- Findings carry no CWE or CVSS: they are no security findings.

## Done

- Each of the wrong addresses that the tools above passed is found, by a test that runs the program.
- A server that counts never sees more requests than allowed, and none before the end of a `Retry-After`.
- Exit code 0 is impossible with an address that was not looked at.
- A password never leaves for another host.
- Every option, exit code and field of the JSON is documented and tested.
