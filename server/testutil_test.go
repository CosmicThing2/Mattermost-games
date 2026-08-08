package main

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
)

// fakeAPI is an in-memory stand-in for the parts of plugin.API the plugin
// actually uses. It embeds the generated mock so it still satisfies the full
// interface: anything the plugin calls that is not implemented here will fail
// loudly rather than quietly returning a zero value.
type fakeAPI struct {
	*plugintest.API

	mu sync.Mutex

	kv       map[string]kvEntry
	users    map[string]*model.User
	channels map[string]*model.Channel
	members  map[string][]string // channel ID -> user IDs

	// dmRecipients maps a bot DM channel to the person it reaches.
	dmRecipients map[string]string

	posts      []*model.Post
	ephemerals []*model.Post
	logs       []string
}

type kvEntry struct {
	value    []byte
	expireAt time.Time
}

func newFakeAPI() *fakeAPI {
	return &fakeAPI{
		API:          &plugintest.API{},
		kv:           map[string]kvEntry{},
		users:        map[string]*model.User{},
		channels:     map[string]*model.Channel{},
		members:      map[string][]string{},
		dmRecipients: map[string]string{},
	}
}

// addUser registers a user and returns their ID.
func (a *fakeAPI) addUser(id, username string) string {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.users[id] = &model.User{Id: id, Username: username}
	return id
}

// addChannel registers a channel with the given members.
func (a *fakeAPI) addChannel(id string, channelType model.ChannelType, memberIDs ...string) {
	a.mu.Lock()
	defer a.mu.Unlock()

	name := id
	if channelType == model.ChannelTypeDirect && len(memberIDs) == 2 {
		name = memberIDs[0] + "__" + memberIDs[1]
	}

	a.channels[id] = &model.Channel{Id: id, Name: name, Type: channelType}
	a.members[id] = memberIDs
}

// --- key value store ---------------------------------------------------

func (a *fakeAPI) KVGet(key string) ([]byte, *model.AppError) {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.getLocked(key), nil
}

// getLocked reads a key, treating an expired entry as absent. The caller must
// hold the mutex.
func (a *fakeAPI) getLocked(key string) []byte {
	entry, ok := a.kv[key]
	if !ok {
		return nil
	}
	if !entry.expireAt.IsZero() && time.Now().After(entry.expireAt) {
		delete(a.kv, key)
		return nil
	}
	return entry.value
}

func (a *fakeAPI) KVSetWithOptions(key string, value []byte, options model.PluginKVSetOptions) (bool, *model.AppError) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if options.Atomic && !bytes.Equal(a.getLocked(key), options.OldValue) {
		return false, nil
	}

	// A nil value is a delete, which is what lets an index key remove itself
	// atomically once its last entry is gone.
	if value == nil {
		delete(a.kv, key)
		return true, nil
	}

	entry := kvEntry{value: value}
	if options.ExpireInSeconds != 0 {
		entry.expireAt = time.Now().Add(time.Duration(options.ExpireInSeconds) * time.Second)
	}
	a.kv[key] = entry

	return true, nil
}

func (a *fakeAPI) KVDelete(key string) *model.AppError {
	a.mu.Lock()
	defer a.mu.Unlock()

	delete(a.kv, key)
	return nil
}

func (a *fakeAPI) KVCompareAndDelete(key string, oldValue []byte) (bool, *model.AppError) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !bytes.Equal(a.getLocked(key), oldValue) {
		return false, nil
	}

	delete(a.kv, key)
	return true, nil
}

func (a *fakeAPI) KVList(page, perPage int) ([]string, *model.AppError) {
	a.mu.Lock()
	defer a.mu.Unlock()

	keys := make([]string, 0, len(a.kv))
	for key := range a.kv {
		if a.getLocked(key) != nil {
			keys = append(keys, key)
		}
	}

	start := page * perPage
	if start >= len(keys) {
		return nil, nil
	}

	return keys[start:min(start+perPage, len(keys))], nil
}

// --- users and channels ------------------------------------------------

func (a *fakeAPI) GetUser(userID string) (*model.User, *model.AppError) {
	a.mu.Lock()
	defer a.mu.Unlock()

	user, ok := a.users[userID]
	if !ok {
		return nil, model.NewAppError("GetUser", "not_found", nil, "", 404)
	}
	return user, nil
}

func (a *fakeAPI) GetUserByUsername(username string) (*model.User, *model.AppError) {
	a.mu.Lock()
	defer a.mu.Unlock()

	for _, user := range a.users {
		if user.Username == username {
			return user, nil
		}
	}
	return nil, model.NewAppError("GetUserByUsername", "not_found", nil, "", 404)
}

func (a *fakeAPI) GetChannel(channelID string) (*model.Channel, *model.AppError) {
	a.mu.Lock()
	defer a.mu.Unlock()

	channel, ok := a.channels[channelID]
	if !ok {
		return nil, model.NewAppError("GetChannel", "not_found", nil, "", 404)
	}
	return channel, nil
}

func (a *fakeAPI) GetChannelMember(channelID, userID string) (*model.ChannelMember, *model.AppError) {
	a.mu.Lock()
	defer a.mu.Unlock()

	for _, memberID := range a.members[channelID] {
		if memberID == userID {
			return &model.ChannelMember{ChannelId: channelID, UserId: userID}, nil
		}
	}
	return nil, model.NewAppError("GetChannelMember", "not_found", nil, "", 404)
}

func (a *fakeAPI) GetChannelMembers(channelID string, page, perPage int) (model.ChannelMembers, *model.AppError) {
	a.mu.Lock()
	defer a.mu.Unlock()

	ids := a.members[channelID]
	start := page * perPage
	if start >= len(ids) {
		return model.ChannelMembers{}, nil
	}

	members := model.ChannelMembers{}
	for _, id := range ids[start:min(start+perPage, len(ids))] {
		members = append(members, model.ChannelMember{ChannelId: channelID, UserId: id})
	}
	return members, nil
}

func (a *fakeAPI) GetDirectChannel(userID1, userID2 string) (*model.Channel, *model.AppError) {
	a.mu.Lock()
	defer a.mu.Unlock()

	id := fmt.Sprintf("dm%d", len(a.dmRecipients))
	for existing, recipient := range a.dmRecipients {
		if recipient == userID1 {
			id = existing
			break
		}
	}

	if _, ok := a.channels[id]; !ok {
		a.channels[id] = &model.Channel{Id: id, Name: userID1 + "__" + userID2, Type: model.ChannelTypeDirect}
		// The plugin only ever opens a DM to deliver news to one person, so
		// recording the recipient is enough to assert on it later.
		a.dmRecipients[id] = userID1
	}

	return a.channels[id], nil
}

// --- posts -------------------------------------------------------------

func (a *fakeAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	a.mu.Lock()
	defer a.mu.Unlock()

	stored := post.Clone()
	stored.Id = model.NewId()
	a.posts = append(a.posts, stored)

	return stored, nil
}

func (a *fakeAPI) SendEphemeralPost(userID string, post *model.Post) *model.Post {
	a.mu.Lock()
	defer a.mu.Unlock()

	stored := post.Clone()
	stored.Id = model.NewId()
	stored.UserId = userID
	a.ephemerals = append(a.ephemerals, stored)

	return stored
}

// --- logging -----------------------------------------------------------

func (a *fakeAPI) LogDebug(msg string, keyValuePairs ...any) { a.log("debug", msg, keyValuePairs) }
func (a *fakeAPI) LogInfo(msg string, keyValuePairs ...any)  { a.log("info", msg, keyValuePairs) }
func (a *fakeAPI) LogWarn(msg string, keyValuePairs ...any)  { a.log("warn", msg, keyValuePairs) }
func (a *fakeAPI) LogError(msg string, keyValuePairs ...any) { a.log("error", msg, keyValuePairs) }

func (a *fakeAPI) log(level, msg string, keyValuePairs []any) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.logs = append(a.logs, fmt.Sprintf("%s: %s %v", level, msg, keyValuePairs))
}

// --- assertions --------------------------------------------------------

// messages returns the text of every channel post made so far.
func (a *fakeAPI) messages() []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	out := make([]string, 0, len(a.posts))
	for _, post := range a.posts {
		text := post.Message
		// Button posts carry their text in an attachment instead.
		if text == "" {
			for _, attachment := range post.Attachments() {
				text += attachment.Text
			}
		}
		out = append(out, text)
	}
	return out
}

// lastMessage returns the most recent channel post, or "" if there are none.
func (a *fakeAPI) lastMessage() string {
	messages := a.messages()
	if len(messages) == 0 {
		return ""
	}
	return messages[len(messages)-1]
}

// directMessages returns the bot's direct messages, keyed by recipient.
func (a *fakeAPI) directMessages() map[string][]string {
	a.mu.Lock()
	defer a.mu.Unlock()

	out := map[string][]string{}
	for _, post := range a.posts {
		if recipient, ok := a.dmRecipients[post.ChannelId]; ok {
			out[recipient] = append(out[recipient], post.Message)
		}
	}
	return out
}

// ephemeralMessages returns the text of every ephemeral post made so far.
func (a *fakeAPI) ephemeralMessages() []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	out := make([]string, 0, len(a.ephemerals))
	for _, post := range a.ephemerals {
		out = append(out, post.Message)
	}
	return out
}

// errorLogs returns any error-level log lines, which a passing test should
// generally have none of.
func (a *fakeAPI) errorLogs() []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	var out []string
	for _, line := range a.logs {
		if strings.HasPrefix(line, "error:") {
			out = append(out, line)
		}
	}
	return out
}

// --- test scaffolding --------------------------------------------------

// testPlugin wires a Plugin up to a fake API with two players in a channel.
type testPlugin struct {
	*Plugin

	api  *fakeAPI
	bot  string
	you  string
	them string

	channelID string
	teamID    string
}

const (
	testChannelID = "channel_id_00000000000000"
	testTeamID    = "team_id_000000000000000000"
)

// newTestPlugin builds a plugin backed by an in-memory API. The channel is an
// open channel with three members, so an opponent is never inferred and the
// tests have to be explicit about who is playing whom.
func newTestPlugin(t *testing.T) *testPlugin {
	t.Helper()

	api := newFakeAPI()

	bot := api.addUser("bot_id_0000000000000000000", "games")
	you := api.addUser("user_you_00000000000000000", "alex")
	them := api.addUser("user_them_0000000000000000", "sam")
	bystander := api.addUser("user_third_000000000000000", "jo")

	api.addChannel(testChannelID, model.ChannelTypeOpen, you, them, bystander)

	return &testPlugin{
		Plugin:    &Plugin{botID: bot},
		api:       api,
		bot:       bot,
		you:       you,
		them:      them,
		channelID: testChannelID,
		teamID:    testTeamID,
	}
}

// start attaches the fake API to the plugin. It is separate from construction
// so a test can adjust the fake before the plugin touches it.
func (tp *testPlugin) start() *testPlugin {
	tp.Plugin.SetAPI(tp.api)
	return tp
}

// command runs a slash command as the given user and returns any ephemeral
// text the plugin replied with.
func (tp *testPlugin) command(t *testing.T, userID, command string) string {
	t.Helper()

	response, appErr := tp.ExecuteCommand(nil, &model.CommandArgs{
		Command:   command,
		UserId:    userID,
		ChannelId: tp.channelID,
		TeamId:    tp.teamID,
	})
	if appErr != nil {
		t.Fatalf("%q returned an app error: %v", command, appErr)
	}
	if response == nil {
		return ""
	}

	return response.Text
}

// say posts a plain message as the given user, driving the message hook the
// same way typing in the channel would.
func (tp *testPlugin) say(userID, message string) {
	tp.MessageHasBeenPosted(nil, &model.Post{
		UserId:    userID,
		ChannelId: tp.channelID,
		Message:   message,
	})
}

// requireContains fails the test unless haystack contains needle.
func requireContains(t *testing.T, haystack, needle, context string) {
	t.Helper()

	if !strings.Contains(haystack, needle) {
		t.Fatalf("%s: expected to find %q in:\n%s", context, needle, haystack)
	}
}

// requireNotContains fails the test if haystack contains needle.
func requireNotContains(t *testing.T, haystack, needle, context string) {
	t.Helper()

	if strings.Contains(haystack, needle) {
		t.Fatalf("%s: did not expect to find %q in:\n%s", context, needle, haystack)
	}
}
