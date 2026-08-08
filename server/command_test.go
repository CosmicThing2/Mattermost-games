package main

import (
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
)

func TestSplitCommand(t *testing.T) {
	tests := []struct {
		input       string
		wantTrigger string
		wantRest    string
	}{
		{"/rps", "rps", ""},
		{"/rps @sam", "rps", "@sam"},
		{"/RPS @sam", "rps", "@sam"},
		{"  /hm  red apple  @sam  ", "hm", "red apple  @sam"},
		{"/8ball will it rain?", "8ball", "will it rain?"},
	}

	for _, test := range tests {
		trigger, rest := splitCommand(test.input)
		if trigger != test.wantTrigger || rest != test.wantRest {
			t.Errorf("splitCommand(%q) = (%q, %q), want (%q, %q)", test.input, trigger, rest, test.wantTrigger, test.wantRest)
		}
	}
}

func TestTrailingMention(t *testing.T) {
	tests := []struct {
		input       string
		wantText    string
		wantMention string
	}{
		{"", "", ""},
		{"@sam", "", "sam"},
		{"apple", "apple", ""},
		{"apple @sam", "apple", "sam"},
		{"red apple @sam", "red apple", "sam"},

		// An email-ish word is not a mention, and a bare "@" is not either.
		{"apple @", "apple @", ""},
	}

	for _, test := range tests {
		text, mention := trailingMention(test.input)
		if text != test.wantText || mention != test.wantMention {
			t.Errorf("trailingMention(%q) = (%q, %q), want (%q, %q)", test.input, text, mention, test.wantText, test.wantMention)
		}
	}
}

func TestIsCancel(t *testing.T) {
	for _, word := range []string{"cancel", "CANCEL", " quit ", "resign", "forfeit", "stop"} {
		if !isCancel(word) {
			t.Errorf("isCancel(%q) = false, want true", word)
		}
	}
	for _, word := range []string{"", "apple", "cancelled", "stopwatch"} {
		if isCancel(word) {
			t.Errorf("isCancel(%q) = true, want false", word)
		}
	}
}

func TestParseMove(t *testing.T) {
	tests := []struct {
		input       string
		wantToken   string
		wantMention string
		wantOK      bool
	}{
		{"a", "a", "", true},
		{"A1", "A1", "", true},
		{" b2 ", "b2", "", true},
		{"a @sam", "a", "sam", true},
		{"C3 @sam", "C3", "sam", true},

		{"", "", "", false},
		{"   ", "", "", false},
		{"hello there friend", "", "", false},
		{"a b", "", "", false},
		{"a @", "", "", false},
	}

	for _, test := range tests {
		token, mention, ok := parseMove(test.input)
		if ok != test.wantOK || token != test.wantToken || mention != test.wantMention {
			t.Errorf("parseMove(%q) = (%q, %q, %t), want (%q, %q, %t)",
				test.input, token, mention, ok, test.wantToken, test.wantMention, test.wantOK)
		}
	}
}

func TestAsLetter(t *testing.T) {
	for _, input := range []string{"a", "Z", "q"} {
		got, ok := asLetter(input)
		if !ok || got != strings.ToUpper(input) {
			t.Errorf("asLetter(%q) = (%q, %t), want (%q, true)", input, got, ok, strings.ToUpper(input))
		}
	}
	for _, input := range []string{"", "ab", "1", "!", "é"} {
		if _, ok := asLetter(input); ok {
			t.Errorf("asLetter(%q) = true, want false", input)
		}
	}
}

func TestOtherDirectMember(t *testing.T) {
	tests := []struct {
		name        string
		channelName string
		userID      string
		want        string
	}{
		{name: "first member", channelName: "aaa__bbb", userID: "aaa", want: "bbb"},
		{name: "second member", channelName: "aaa__bbb", userID: "bbb", want: "aaa"},
		{name: "self DM has no other member", channelName: "aaa__aaa", userID: "aaa", want: ""},
		{name: "stranger", channelName: "aaa__bbb", userID: "ccc", want: ""},
		{name: "not a DM name", channelName: "town-square", userID: "aaa", want: ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := otherDirectMember(test.channelName, test.userID); got != test.want {
				t.Errorf("otherDirectMember(%q, %q) = %q, want %q", test.channelName, test.userID, got, test.want)
			}
		})
	}
}

// In a DM, and in a two-person channel, naming an opponent is unnecessary.
func TestOpponentIsInferredWhenThereIsOnlyOneCandidate(t *testing.T) {
	tp := newTestPlugin(t)

	const dmChannel = "dm_channel_0000000000000000"
	tp.api.addChannel(dmChannel, model.ChannelTypeDirect, tp.you, tp.them)

	const pairChannel = "pair_channel_00000000000000"
	tp.api.addChannel(pairChannel, model.ChannelTypePrivate, tp.you, tp.them)

	tp.start()

	for _, channelID := range []string{dmChannel, pairChannel} {
		opponentID, err := tp.resolveOpponent(channelID, tp.you, "")
		if err != nil {
			t.Fatalf("resolveOpponent(%q): %v", channelID, err)
		}
		if opponentID != tp.them {
			t.Errorf("resolveOpponent(%q) = %q, want %q", channelID, opponentID, tp.them)
		}
	}

	// The busy three-person channel stays an open challenge.
	opponentID, err := tp.resolveOpponent(tp.channelID, tp.you, "")
	if err != nil {
		t.Fatalf("resolveOpponent: %v", err)
	}
	if opponentID != openChallenge {
		t.Errorf("resolveOpponent in a busy channel = %q, want an open challenge", opponentID)
	}
}

func TestResolveMentionRejectsBadTargets(t *testing.T) {
	tp := newTestPlugin(t).start()

	tests := []struct {
		name    string
		mention string
		want    string
	}{
		{name: "unknown user", mention: "nobody", want: "couldn't find"},
		{name: "yourself", mention: "alex", want: "against yourself"},
		{name: "the bot", mention: "games", want: "bot"},
	}

	// The bot has to look like a bot for that case to be meaningful.
	tp.api.users[tp.bot].IsBot = true

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := tp.resolveMention(tp.channelID, tp.you, test.mention)
			if err == nil {
				t.Fatal("expected an error")
			}
			msg, ok := asPlayerError(err)
			if !ok {
				t.Fatalf("expected a player-facing error, got %v", err)
			}
			requireContains(t, msg, test.want, test.name)
		})
	}
}

func TestResolveMentionRejectsNonMembers(t *testing.T) {
	tp := newTestPlugin(t)
	tp.api.addUser("user_outsider_000000000000", "kim")
	tp.start()

	_, err := tp.resolveMention(tp.channelID, tp.you, "kim")
	if err == nil {
		t.Fatal("expected an error for someone outside the channel")
	}

	msg, _ := asPlayerError(err)
	requireContains(t, msg, "isn't in this channel", "non-member mention")
}

func TestUnknownCommandIsReportedGently(t *testing.T) {
	tp := newTestPlugin(t).start()

	reply := tp.command(t, tp.you, "/nonsense")
	requireContains(t, reply, "/games", "unknown command points at the help")
}

func TestHelpMentionsEveryCommand(t *testing.T) {
	help := helpText()

	for _, trigger := range []string{cmdRPS, cmdRock, cmdPaper, cmdScissors, cmdHangman, cmdHangmanLong, cmdTTT, cmdTTTLong, cmdRoll, cmdFlip, cmdEightBall} {
		requireContains(t, help, "/"+trigger, "help text")
	}
}

// Every registered command must have a handler, and every handler a command.
func TestRegisteredCommandsAllDispatch(t *testing.T) {
	tp := newTestPlugin(t).start()

	for _, command := range tp.commands() {
		reply := tp.command(t, tp.you, "/"+command.Trigger)
		if strings.Contains(reply, "I don't know") {
			t.Errorf("/%s is registered but has no handler", command.Trigger)
		}
	}
}
