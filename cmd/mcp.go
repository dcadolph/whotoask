package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/mcp"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/recall"
	"github.com/dcadolph/whotoask/internal/resolve"
)

// mcpAskLimit bounds results per section for MCP answers.
const mcpAskLimit = 25

// newMCPCmd builds the mcp command, which serves whotoask's index to MCP
// clients such as Claude Code and Claude Desktop over stdio.
func newMCPCmd(opts *options) *cobra.Command {
	var (
		embedModel string
		ollamaURL  string
	)
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Serve whotoask to MCP clients over stdio",
		Long: `Serve the index over the Model Context Protocol, so agent clients can ask
who to talk to mid-conversation. Register it once:

  Claude Code:     claude mcp add whotoask -- whotoask mcp
  Claude Desktop:  add {"whotoask": {"command": "whotoask", "args": ["mcp"]}}
                   under mcpServers in claude_desktop_config.json

Tools: whotoask_ask (keyword or semantic order), whotoask_recall (past
conversations you took part in, from your own record), whotoask_person (full
profile), and whotoask_directory (people, channels, teams, topics). There is
no llm mode here on purpose: the calling agent is already a model, so it
gets candidates, best match first, with reasons, and does its own reading.

Answers flow to whichever agent you wire this into, and to that agent's
model. Wiring it in is the opt-in.`,
		Args: noArgs(),
		RunE: func(cmd *cobra.Command, _ []string) error {
			ix, err := opts.loadIndex(cmd)
			if err != nil {
				return noIndexError(err)
			}
			eng := engine.New(ix, opts.pol)
			applyFeedback(eng, opts, cmd.ErrOrStderr())

			store, err := opts.loadEpisodes(cmd)
			if err != nil {
				return err
			}
			st, err := opts.store()
			if err != nil {
				return err
			}
			me, noMe := st.OwnRecord(ix)
			if noMe != nil && !errors.Is(noMe, engine.ErrNoIdentity) {
				return noMe
			}
			srv := mcp.New("whotoask", version, cmd.ErrOrStderr())
			registerMCPTools(srv, eng, embedModel, ollamaURL)
			registerRecallTool(srv, eng.Recaller(store), me, noMe)
			fmt.Fprintln(cmd.ErrOrStderr(), "whotoask mcp: serving on stdio")
			return srv.Serve(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
	f := cmd.Flags()
	f.StringVar(&embedModel, "embed-model", "",
		"Ollama embed model for semantic mode (default nomic-embed-text).")
	f.StringVar(&ollamaURL, "ollama-url", "http://localhost:11434", "Ollama base URL.")
	return cmd
}

// registerRecallTool wires the recall tool, which answers what the person running whotoask
// worked through before. It answers only for me, their own record, and takes no person, so an
// agent cannot use it to read anyone else's history. With no record tied every call returns
// noMe, which says how one gets tied.
func registerRecallTool(srv *mcp.Server, res *recall.Resolver, me model.ID, noMe error) {
	if noMe == nil {
		noMe = engine.ErrNoIdentity
	}
	srv.AddTool(mcp.Tool{
		Name: "whotoask_recall",
		Description: "Find the past conversation where the person running whotoask worked something " +
			"out, and who was in it. Returns people, place, date, and a link back to the " +
			"conversation, never the messages themselves. It answers only for that person's own " +
			"record, the one whotoask me shows, and takes no person." + mcpNotFor,
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"question": {"type": "string", "description": "What was worked out, e.g. certificate renewal."},
				"limit": {"type": "integer", "minimum": 1, "maximum": 25,
					"description": "Maximum conversations to return, default 5."}
			},
			"required": ["question"],
			"additionalProperties": false
		}`),
	}, func(ctx context.Context, args json.RawMessage) (string, error) {
		var in struct {
			// Question is what the caller is trying to remember.
			Question string `json:"question"`
			// Limit caps conversations returned.
			Limit int `json:"limit"`
		}
		dec := json.NewDecoder(bytes.NewReader(args))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil && !errors.Is(err, io.EOF) {
			return "", errors.New("whotoask_recall takes only a question and a limit: " +
				"it answers for your own record and takes no person")
		}
		if in.Question == "" {
			return "", errors.New("whotoask_recall needs a question")
		}
		if me == "" {
			return "", fmt.Errorf("whotoask_recall: %w", noMe)
		}
		if in.Limit <= 0 || in.Limit > mcpAskLimit {
			in.Limit = 5
		}
		return marshalMCP(res.Resolve(ctx, recall.Query{Text: in.Question, Person: me, Limit: in.Limit}))
	})
}

// mcpNotFor closes every tool description, so the calling model reads the
// limit on use alongside what the tool does.
const mcpNotFor = " WhoToAsk describes the record, not the person. " +
	"Do not use it to judge anyone: " + notForList

// registerMCPTools wires the ask, person, and directory tools over the engine.
func registerMCPTools(srv *mcp.Server, eng *engine.Engine, embedModel, ollamaURL string) {
	dir := resolve.BuildDirectory(eng.Index())
	registerMCPAsk(srv, eng, embedModel, ollamaURL)
	registerMCPPerson(srv, eng)
	registerMCPDirectory(srv, &dir)
}

// registerMCPAsk wires the ask tool, keyword or semantic, over the engine.
func registerMCPAsk(srv *mcp.Server, eng *engine.Engine, embedModel, ollamaURL string) {
	srv.AddTool(mcp.Tool{
		Name: "whotoask_ask",
		Description: "Find who to talk to and which channel to ask in about a topic, " +
			"best match first, from the organization's indexed work tools. Rows carry reasons " +
			"when the record gives them, and a match strength that never rises down the list." +
			mcpNotFor,
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"question": {"type": "string", "description": "What you need help with, e.g. billing retries."},
				"mode": {"type": "string", "enum": ["keyword", "semantic"],
					"description": "keyword (default) matches words with typo tolerance; semantic matches meaning and needs an index built with --embed."},
				"limit": {"type": "integer", "minimum": 1, "maximum": 25,
					"description": "Maximum results per section, default 5."}
			},
			"required": ["question"],
			"additionalProperties": false
		}`),
	}, func(ctx context.Context, args json.RawMessage) (string, error) {
		var in struct {
			// Question is what the caller needs help with.
			Question string `json:"question"`
			// Mode selects keyword or semantic matching.
			Mode string `json:"mode"`
			// Limit caps results per section.
			Limit int `json:"limit"`
		}
		if err := json.Unmarshal(args, &in); err != nil || in.Question == "" {
			return "", fmt.Errorf("whotoask_ask needs a question")
		}
		if in.Mode == "llm" {
			return "", fmt.Errorf("no llm mode here: you are the model; use keyword or semantic")
		}
		if in.Limit <= 0 || in.Limit > mcpAskLimit {
			in.Limit = 5
		}
		ans, err := eng.Ask(ctx, in.Question, in.Limit, engine.ResolverConfig{
			Mode: in.Mode, EmbedModel: embedModel, OllamaURL: ollamaURL, Provider: "ollama",
		})
		if err != nil {
			return "", err
		}
		return marshalMCP(ans.View(in.Question))
	})
}

// registerMCPPerson wires the tool that returns one person's profile.
func registerMCPPerson(srv *mcp.Server, eng *engine.Engine) {
	srv.AddTool(mcp.Tool{
		Name: "whotoask_person",
		Description: "The record whotoask holds on one person: title, team, org, manager, " +
			"merged identities, channels, and the topics they are on record for. " +
			"Use the id from whotoask_ask results." + mcpNotFor,
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"id": {"type": "string", "description": "The person's canonical identifier, usually an email."}
			},
			"required": ["id"],
			"additionalProperties": false
		}`),
	}, func(_ context.Context, args json.RawMessage) (string, error) {
		var in struct {
			// ID is the person's canonical identifier.
			ID string `json:"id"`
		}
		if err := json.Unmarshal(args, &in); err != nil || in.ID == "" {
			return "", fmt.Errorf("whotoask_person needs an id")
		}
		profile, ok := eng.Person(in.ID)
		if !ok {
			return "", fmt.Errorf("unknown person: %s", in.ID)
		}
		return marshalMCP(profile)
	})
}

// registerMCPDirectory wires the tool that lists one directory of the index.
func registerMCPDirectory(srv *mcp.Server, dir *resolve.Directory) {
	srv.AddTool(mcp.Tool{
		Name: "whotoask_directory",
		Description: "Browse everything indexed: people by name with title, team, and org, " +
			"channels with member counts, teams with sizes, or topics with how many people " +
			"are on record for each." + mcpNotFor,
		InputSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"kind": {"type": "string", "enum": ["people", "channels", "teams", "topics"],
					"description": "Which directory to list."}
			},
			"required": ["kind"],
			"additionalProperties": false
		}`),
	}, func(_ context.Context, args json.RawMessage) (string, error) {
		var in struct {
			// Kind names the directory to list.
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return "", fmt.Errorf("whotoask_directory needs a kind")
		}
		switch in.Kind {
		case "people":
			return marshalMCP(dir.People)
		case "channels":
			return marshalMCP(dir.Channels)
		case "teams":
			return marshalMCP(dir.Teams)
		case "topics":
			return marshalMCP(dir.Topics)
		default:
			return "", fmt.Errorf("unknown kind %q (want people, channels, teams, or topics)", in.Kind)
		}
	})
}

// marshalMCP renders a tool payload as compact JSON text.
func marshalMCP(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("encode: %w", err)
	}
	return string(raw), nil
}
