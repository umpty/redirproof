# Output for programs

`redirproof check --json` prints one JSON object on each line. Within a major version fields are added, and never renamed or removed. A value in a query that is not in the map is `***`, unless `--show-values` is given.

## `address`

One for every look at an old address, in the order of the map.

| Field | Holds |
|---|---|
| `type` | `address` |
| `line` | The line in the map |
| `old` | The old address as it was asked for |
| `as` | The way of `--also`, or empty for the address as the map has it |
| `expected` | The new address, `410` or `404` |
| `result` | `ok`, `faulty` when something is certainly wrong, `unsettled` when it could not be judged, `not reached` when the run was stopped before |
| `end` | Where the redirects ended |
| `status` | The status there, or 0 when there was no answer or the way was not followed to its end |
| `hops` | Each redirect, with `status`, `from` and `to` |
| `findings` | What is not right, the most serious first, each with `kind`, `text` and `certain` |
| `allowed` | The same for what `--allow` let through |

Pages that show the same as others have one finding `same-page` each, while the text for people has one line for all of them.

`redirproof help check` explains every kind.

## `known`

One for every address in a file of `--known` that is not in the map, the most frequent first, and one for the lines that could not be read.

| Field | Holds |
|---|---|
| `type` | `known` |
| `address` | The address, without what may be about a person. For lines that could not be read it is their number |
| `file` | The file where it was found first |
| `count` | How many times |
| `kind` | `lost`, `spelling` or `unread` |
| `certain` | Whether it is a fault, and not only a doubt |
| `allowed` | Whether `--allow` let it through |
| `text` | The same in words |

## `note`

| Field | Holds |
|---|---|
| `type` | `note` |
| `text` | What was left out, guessed or not looked at |
| `limit` | Whether the verdict holds only with this note. `--quiet` leaves the others out of the text |

## `summary`

The last line. When it is missing, the output was cut off.

| Field | Holds |
|---|---|
| `type` | `summary` |
| `version` | The version of redirproof |
| `result` | `ok`, `faulty` or `unsettled`, with exit codes 0, 1 and 3 |
| `text` | The same in words |
| `addresses` | Old addresses in the map |
| `looks` | Looks at them, which is more with `--also` |
| `ok` | Looks without a finding |
| `not_reached` | Looks that the run did not get to |
| `kinds` | Findings by kind. A look with more findings counts for the most serious one |
| `allowed` | What `--allow` let through, by kind |
| `requests` | Requests that were sent |

# Table

`redirproof check --csv` prints the columns `line`, `old`, `as`, `expected`, `result`, `kind`, `reason`, `end`, `status` and `redirects`, with the meaning of above. `kind` is the most serious finding and `reason` has all of them. Known addresses that are not in the map come last, without a `line`. The notes and the verdict go to standard error.
