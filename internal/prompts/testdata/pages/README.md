# Sample pages

Text snapshots of web pages in the format the browser tool returns: a page
header, then a YAML-like accessibility tree where each control carries a
`[ref=...]` marker. They are the corpus the compact rendering in
`../../page.go` is checked against. `internal/prompts/page_test.go` reads every
`*.txt` here.

The first six are synthetic. The sites, names, reviews and prices are invented; the
node kinds, nesting and sizes are what a real page of that kind looks like.

| file | shaped like |
| --- | --- |
| `tripboard-trip.txt` | a long trip plan: many place cards, each with a long description, buttons and links |
| `stayfinder-search.txt` | a hotel page with room prices in the card names and a long run of guest reviews |
| `bunkroom-room.txt` | a hostel room page: a price far from the button, a calendar, hundreds of buttons |
| `tablebook-restaurant.txt` | a restaurant booking page whose times are `option`s in a dropdown |
| `showtimes-plus-theater.txt` | a cinema listing with ad frames first and the showtimes tens of thousands of characters in |
| `harbor-museum-visit.txt` | a museum visit page with an admissions table |

The two `code-sent-*` files are captures of this repo's own test site
(`testsite/fixtures/code-sent`). The first is the sign-in form with a code
typed in. The second is the same page after a wrong code was sent, at another
address. The test for diffing across an address uses them as a pair.

Several tests assert on strings in these files, so changing a file means
changing the strings in `page_test.go` with it.
