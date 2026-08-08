package main

import (
	"fmt"
	"sync"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

// Plugin implements the games plugin. All game state lives in the plugin KV
// store rather than in memory, so nothing breaks when Mattermost runs several
// nodes in a cluster.
type Plugin struct {
	plugin.MattermostPlugin

	// botID is the account the plugin posts as. Set once during OnActivate.
	botID string

	// sweeperStop is closed by OnDeactivate to shut the expiry loop down;
	// sweeperWG waits for it to actually finish.
	sweeperStop chan struct{}
	sweeperWG   sync.WaitGroup
}

func (p *Plugin) OnActivate() error {
	botID, err := p.API.EnsureBotUser(&model.Bot{
		Username:    "games",
		DisplayName: "Games",
		Description: "Runs Rock Paper Scissors, Hangman and Tic Tac Toe.",
	})
	if err != nil {
		return fmt.Errorf("failed to ensure games bot: %w", err)
	}
	p.botID = botID

	for _, command := range p.commands() {
		if err := p.API.RegisterCommand(command); err != nil {
			return fmt.Errorf("failed to register /%s: %w", command.Trigger, err)
		}
	}

	p.startSweeper()

	return nil
}

func (p *Plugin) OnDeactivate() error {
	p.stopSweeper()
	return nil
}

// commands builds every slash command the plugin registers. Autocomplete data
// is what makes the commands discoverable in the message box, so each one
// carries a hint and description.
func (p *Plugin) commands() []*model.Command {
	opponentHint := "[@opponent]"
	opponentHelp := "Who to play against. Optional in a DM, or in a channel to leave the challenge open to anyone."

	rps := model.NewAutocompleteData(cmdRPS, opponentHint, "Challenge someone to Rock Paper Scissors")
	rps.AddTextArgument(opponentHelp, opponentHint, "")

	hangman := model.NewAutocompleteData(cmdHangman, "<word> "+opponentHint, "Set a word for someone to guess")
	hangman.AddTextArgument("The word or phrase to be guessed.", "<word>", "")
	hangman.AddTextArgument(opponentHelp, opponentHint, "")

	ttt := model.NewAutocompleteData(cmdTTT, opponentHint, "Challenge someone to Tic Tac Toe")
	ttt.AddTextArgument(opponentHelp, opponentHint, "")

	roll := model.NewAutocompleteData(cmdRoll, "[NdS+M]", "Roll dice, for example 2d6+1")
	roll.AddTextArgument("Dice to roll, such as d20 or 2d6+1. Defaults to a single d6.", "[NdS+M]", "")

	flip := model.NewAutocompleteData(cmdFlip, "", "Flip a coin")

	eightBall := model.NewAutocompleteData(cmdEightBall, "<question>", "Ask the magic 8-ball")
	eightBall.AddTextArgument("The question to ask.", "<question>", "")

	games := model.NewAutocompleteData(cmdGames, "", "Show help for all the games")

	newCommand := func(trigger, displayName, description, hint string, data *model.AutocompleteData) *model.Command {
		return &model.Command{
			Trigger:          trigger,
			AutoComplete:     true,
			AutoCompleteDesc: description,
			AutoCompleteHint: hint,
			DisplayName:      displayName,
			Description:      description,
			AutocompleteData: data,
		}
	}

	commands := []*model.Command{
		newCommand(cmdRPS, "Rock Paper Scissors", "Challenge someone to Rock Paper Scissors", opponentHint, rps),
		newCommand(cmdHangman, "Hangman", "Set a word for someone to guess", "<word> "+opponentHint, hangman),
		newCommand(cmdTTT, "Tic Tac Toe", "Challenge someone to Tic Tac Toe", opponentHint, ttt),
		newCommand(cmdRoll, "Roll dice", "Roll dice, for example 2d6+1", "[NdS+M]", roll),
		newCommand(cmdFlip, "Flip a coin", "Flip a coin", "", flip),
		newCommand(cmdEightBall, "Magic 8-ball", "Ask the magic 8-ball", "<question>", eightBall),
		newCommand(cmdGames, "Games help", "Show help for all the games", "", games),
	}

	// The throw commands and the long-form aliases do the same work as their
	// primaries, so they are registered without autocomplete clutter beyond a
	// one-line description.
	for _, alias := range []struct{ trigger, description string }{
		{cmdRock, "Throw rock in your Rock Paper Scissors game"},
		{cmdPaper, "Throw paper in your Rock Paper Scissors game"},
		{cmdScissors, "Throw scissors in your Rock Paper Scissors game"},
		{cmdHangmanLong, "Alias for /" + cmdHangman},
		{cmdTTTLong, "Alias for /" + cmdTTT},
	} {
		commands = append(commands, newCommand(
			alias.trigger,
			alias.description,
			alias.description,
			opponentHint,
			model.NewAutocompleteData(alias.trigger, opponentHint, alias.description),
		))
	}

	return commands
}

// ephemeral builds a command response only the invoking user will see. It is
// the default for anything that is feedback rather than gameplay.
func ephemeral(format string, args ...any) *model.CommandResponse {
	return &model.CommandResponse{
		ResponseType: model.CommandResponseTypeEphemeral,
		Text:         fmt.Sprintf(format, args...),
	}
}

// post publishes a message into a game's thread as the games bot.
func (p *Plugin) post(g *Game, message string) error {
	_, err := p.createPost(g.ChannelID, g.RootPostID, message)
	return err
}

// createPost publishes a message to the channel as the games bot.
func (p *Plugin) createPost(channelID, rootID, message string) (*model.Post, error) {
	created, appErr := p.API.CreatePost(&model.Post{
		UserId:    p.botID,
		ChannelId: channelID,
		RootId:    rootID,
		Message:   message,
	})
	if appErr != nil {
		return nil, fmt.Errorf("failed to create post: %w", appErr)
	}
	return created, nil
}

// postWithActions publishes a message carrying interactive buttons.
func (p *Plugin) postWithActions(channelID, rootID, message string, actions []*model.PostAction) (*model.Post, error) {
	post := &model.Post{
		UserId:    p.botID,
		ChannelId: channelID,
		RootId:    rootID,
	}
	model.ParseSlackAttachment(post, []*model.SlackAttachment{{
		Text:    message,
		Actions: actions,
	}})

	created, appErr := p.API.CreatePost(post)
	if appErr != nil {
		return nil, fmt.Errorf("failed to create post: %w", appErr)
	}
	return created, nil
}

// postEphemeral shows a message to one user in a channel without storing it.
func (p *Plugin) postEphemeral(userID, channelID, rootID, message string) {
	p.API.SendEphemeralPost(userID, &model.Post{
		UserId:    p.botID,
		ChannelId: channelID,
		RootId:    rootID,
		Message:   message,
	})
}

// postDM sends a direct message from the bot to a single user. It is used for
// news a player needs even though they are not looking at the channel, such as
// their opponent never having responded.
func (p *Plugin) postDM(userID, message string) error {
	channel, appErr := p.API.GetDirectChannel(userID, p.botID)
	if appErr != nil {
		return fmt.Errorf("failed to open direct channel: %w", appErr)
	}

	_, appErr = p.API.CreatePost(&model.Post{
		UserId:    p.botID,
		ChannelId: channel.Id,
		Message:   message,
	})
	if appErr != nil {
		return fmt.Errorf("failed to send direct message: %w", appErr)
	}

	return nil
}

// mention renders a user ID as an @-mention, falling back to a neutral label
// if the account cannot be read.
func (p *Plugin) mention(userID string) string {
	user, appErr := p.API.GetUser(userID)
	if appErr != nil || user == nil {
		return "someone"
	}
	return "@" + user.Username
}

func main() {
	plugin.ClientMain(&Plugin{})
}
