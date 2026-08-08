# Mattermost Games

A Mattermost plugin that adds Rock Paper Scissors, Hangman and Tic Tac Toe to
your channels, plus a dice roller, a coin flip and a magic 8-ball.

Everything is played in the channel with slash commands, buttons and ordinary
typed messages. There is no web app bundle — it is a single Go server plugin.

---

## The games

### :fist_raised::raised_hand::v: Rock Paper Scissors

```
/rps [@opponent]
```

The plugin posts a challenge with three buttons. Each player either taps a
button or types `/rock`, `/paper` or `/scissors`.

Your throw is stored privately. The channel only ever sees that you have
chosen — never what you chose — until both players are in, at which point the
plugin posts **"Rock, paper, scissors… show!"** and reveals both throws and the
winner.

### :performing_arts: Hangman

```
/hm <word> [@opponent]
/hangman <word> [@opponent]
```

Your word is never posted to the channel; only you see it, in the reply to your
command. The channel gets the gallows, the blanked-out word and the guess
count:

```
  +---+
  |   |
  O   |
 /|   |
      |
      |
=========

_ P P _ E
```

The other player guesses by **typing a single letter** into the channel. Every
guess redraws the board, and repeated letters are caught and pointed out
privately without costing a life. Six wrong guesses ends it; solving it gets
you `:tada: Correct!` and some confetti.

Words may contain spaces, hyphens and apostrophes, which are revealed for free.

### :game_die: Tic Tac Toe

```
/ttt [@opponent]
/tictactoe [@opponent]
```

The challenger is `:x:` and moves first. The board is drawn as a grid with
columns **A**–**C** and rows **1**–**3**, and you take your turn by **typing a
square** such as `B2`.

The plugin enforces turn order, rejects squares that are already taken, and
announces the win or the draw as soon as it happens.

### The extras

| Command | What it does |
| --- | --- |
| `/roll` | Rolls one d6 |
| `/roll d20` | Rolls a twenty-sided die |
| `/roll 2d6+1` | Rolls two d6 and adds one, showing each die |
| `/flip` | Flips a coin |
| `/8ball <question>` | Asks the magic 8-ball |
| `/games` | Shows all of the above in-channel |

---

## How the plugin decides who you are playing

You never *have* to name an opponent, but you always can.

| Where you are | What `/ttt` on its own does |
| --- | --- |
| A direct message | Plays against the other person |
| A channel with exactly two members | Plays against the other person |
| Any bigger channel | Posts an **open challenge** that the first person to respond claims |

Naming someone — `/ttt @sam` — always takes precedence, and is checked: the
plugin will not let you challenge yourself, a bot, a deactivated account, or
somebody who is not in the channel and would never see the game.

Answering an open challenge is just playing: type a letter at an open Hangman
word, tap a button or type `/rock` at an open Rock Paper Scissors challenge, or
type a square at an open Tic Tac Toe board once the challenger has opened.

### One game per opponent

You can run **one game of each type against each opponent in each channel**.
Trying to start a second game with the same person in the same channel is
blocked, and so is opening a second unclaimed challenge of the same type.

That limit is per *pair*, so playing Sam and Jo at Hangman simultaneously is
fine. If you do that and then type a bare letter, the plugin cannot tell which
board you mean, so it asks you — privately — to add the name:

```
a @sam
```

The same works for squares (`B2 @jo`) and throws (`/rock @sam`).

### Abandoned games

A game that nobody finishes is discarded after **24 hours**, and whoever was
left waiting gets a direct message telling them the other player never
responded. If nobody ever claimed an open challenge, the person who posted it
is told that instead.

To abandon a game before then, run `/rps cancel`, `/hm cancel` or `/ttt cancel`
(`quit`, `resign`, `forfeit` and `stop` all work too). Cancelling a Hangman
game reveals the word.

---

## Installing

Download the bundle from the releases page, or build it yourself:

```bash
make dist
```

That produces `dist/com.cosmicthing2.games-<version>.tar.gz`. Upload it in
Mattermost under **System Console → Plugins → Plugin Management**, then enable
it.

The plugin creates a bot account called `@games`, which is what posts the
boards and sends the abandonment notices.

**Minimum server version:** 7.0.0

---

## How it works

| File | Responsibility |
| --- | --- |
| `server/plugin.go` | Plugin lifecycle, bot setup, command registration, posting helpers |
| `server/command.go` | Slash command routing, argument parsing, game selection |
| `server/store.go` | KV persistence and the indexes that make lookups cheap |
| `server/game.go` | The stored shape of a game |
| `server/opponent.go` | Working out who you are playing, and the one-game-per-opponent rule |
| `server/rps.go`, `server/hangman.go`, `server/tictactoe.go` | The games themselves |
| `server/message.go` | The hook that turns typed letters and squares into moves |
| `server/http.go` | The endpoint behind the Rock Paper Scissors buttons |
| `server/expiry.go` | The 24 hour sweeper and its notices |
| `server/fun.go` | Dice, coin and 8-ball |

A few things worth knowing if you are changing it:

**State lives in the KV store, never in memory.** Mattermost can run several
plugin instances in a cluster, so a map on the `Plugin` struct would not be
shared. Games are written under `game:<id>`, and two index keys make the hot
paths cheap: `idx:<type>:<channel>:<user>` answers "what is this person
playing here?" without a scan, and `open:<type>:<channel>` answers "what
challenges are going begging?".

**Every state change is a compare-and-set.** Two players clicking at the same
instant must not lose a move or reveal a game twice, so `updateGame` reads,
mutates and writes atomically, retrying if it loses the race. That is also what
makes "both players have now thrown" fire exactly once.

**The message hook is deliberately shy.** `MessageHasBeenPosted` sees every
message in every channel, so it returns immediately unless the message is
*exactly* a bare letter or a bare square, and the sender actually has a
matching game running in that channel. Ordinary conversation never reaches the
game logic, mistyped moves are answered privately, and bystanders are ignored
in silence.

**Expiry is claimed by deleting.** Every node in a cluster runs the sweeper. A
node only sends the abandonment notice if it wins the compare-and-delete on the
game record, so the notice goes out exactly once.

## Developing

```bash
make check-style   # gofmt and go vet
make test          # the full suite, with the race detector
make coverage      # the suite plus a coverage summary
make dist          # cross-compile and bundle
```

The tests run the real plugin against an in-memory fake of the Mattermost API
(`server/testutil_test.go`), so a test can play a whole game through the same
entry points a user would and then assert on what was posted. The fake embeds
the generated `plugintest.API` mock, which means any API call the plugin makes
that the fake has not implemented fails loudly rather than silently returning
nothing.
