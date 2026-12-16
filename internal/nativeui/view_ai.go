package nativeui

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/code"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/markdown"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

var profileLabels = map[string]string{
	"safeguarded": "Radar safeguards",
	"full-local":  "My agent setup",
}

func profileLabel(p string) string { return orDefault(profileLabels[p], p) }

func runStatusTag(c *ui.Context, status string) {
	tone := ToneNeutral
	switch status {
	case "running", "stopping":
		tone = ToneDegraded
	case "done":
		tone = ToneHealthy
	case "error", "stale":
		tone = ToneUnhealthy
	}
	label := map[string]string{
		"running": "Investigating", "stopping": "Stopping", "done": "Done",
		"error": "Failed", "stopped": "Stopped", "stale": "Interrupted",
	}[status]
	statusTag(c, orDefault(label, status), tone)
}

func (a *App) aiPage(c *ui.Context, tk *theme.Tokens) {
	v := a.ai
	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		if r := v.open; r != nil {
			a.aiRunPage(c, tk, r)
			return
		}
		pageHeader(c, tk, "AI investigations", "Your own agent CLI investigates through Radar's read-only tools", v.agentsLoading && !v.agentsLoaded, func() {
			if action.Button(c.Key("mcp"), "Connect an AI tool (MCP)", action.ButtonProps{Size: theme.Small}).Clicked() {
				a.openMCPDialog()
			}
		})
		ui.Scroll(c.Key("ai-scroll")).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c).Gap(12).MaxWidth(880).Children(func() {
				a.aiSetupCard(c, tk)
				if v.agents.Enabled {
					a.aiAskCard(c, tk)
				}
				a.aiRunsCard(c, tk)
			})
		})
	})
}

func (a *App) aiSetupCard(c *ui.Context, tk *theme.Tokens) {
	v := a.ai
	if v.agentsErr != nil {
		feedback.Alert(c, "Could not read the AI agents", feedback.AlertProps{Type: feedback.Error, Description: v.agentsErr.Error(), Selectable: true})
		return
	}
	if !v.agentsLoaded {
		return
	}
	if !v.agents.Eligible {
		msg := "AI investigations are off in this Radar"
		if v.agents.UnavailableReason == "no-mcp" {
			msg = "AI investigations need Radar's MCP server, which is off"
		}
		feedback.Alert(c, msg, feedback.AlertProps{Type: feedback.Info, Variant: feedback.Outlined})
		return
	}
	card(c.Key("agent"), tk, "Agent", func() {
		agents := v.usableAgents()
		if len(agents) == 0 {
			desc := "Install Claude Code, Codex, Cursor CLI or OpenCode and sign in to it, then check again. " +
				"Radar runs it on this machine under your own account."
			if v.agents.CLIOverride {
				desc = "RADAR_AI_CLI_BIN is set, and Radar cannot drive the CLI it names."
			}
			display.Empty(c, display.EmptyProps{Icon: lucide.Sparkles(), Title: "No agent CLI found", Description: desc})
		} else {
			ag, profile, _ := v.chosen()
			ui.Row(c).Gap(12).AlignItems(ui.Center).Wrap().Children(func() {
				opts := make([]field.SelectOption, 0, len(agents))
				for _, x := range agents {
					label := orDefault(x.Label, x.Name)
					if x.Version != "" {
						label += " " + x.Version
					}
					opts = append(opts, field.SelectOption{Value: x.Name, Label: label})
				}
				name := ag.Name
				ui.Box(c.Key("agent-pick")).Width(240).Children(func() {
					if field.Select(c, &name, field.SelectProps{Options: opts, Size: theme.Small}).Changed() {
						// A model or effort belongs to the agent it was chosen for.
						a.SetAIChoice(AIChoice{Agent: name})
						_ = a.keepAIChoice() // logged there; the choice still holds for this run of the app
					}
				})
				if len(ag.Profiles) > 1 {
					labels := make([]string, len(ag.Profiles))
					idx := 0
					for i, p := range ag.Profiles {
						labels[i] = profileLabel(p)
						if p == profile {
							idx = i
						}
					}
					if action.Segmented(c.Key("profile"), &idx, labels, action.SegmentedProps{Size: theme.Small}).Changed() {
						next := AIChoice{Agent: ag.Name, Profile: ag.Profiles[idx]}
						if ag.Name == v.agent {
							next.Model, next.Effort = v.model, v.effort
						}
						a.SetAIChoice(next)
						_ = a.keepAIChoice()
					}
				}
			})
			if profile == "safeguarded" {
				ui.Text(c, "Radar safeguards: the agent gets only Radar's read-only investigation tools.").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
			} else {
				ui.Text(c, "My agent setup: the agent keeps its own tools and MCP servers, which Radar cannot constrain.").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
			}
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if action.Button(c.Key("check"), "Check again", action.ButtonProps{Size: theme.Small}).Disabled(v.agentsLoading).Clicked() {
				a.loadAIAgents(true)
			}
			if v.agentsLoading {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			}
		})
	})
}

// askNamespaces are where a question starts looking.
func (a *App) askNamespaces() []string {
	if a.ai.scope != nil {
		return *a.ai.scope
	}
	return a.selectedNamespaces()
}

func (a *App) aiAskCard(c *ui.Context, tk *theme.Tokens) {
	v := a.ai
	card(c.Key("ask"), tk, "Ask a question", func() {
		field.TextArea(c.Key("question"), &v.question, field.TextAreaProps{
			Placeholder: "Why are the pods in shop restarting?", MinRows: 2, MaxRows: 6,
		}).Label("Question")
		scope := "Starts looking across the cluster."
		nss := a.askNamespaces()
		if len(nss) > 0 {
			scope = "Starts looking in " + strings.Join(nss, ", ") + "."
		}
		ui.Text(c, scope+" To investigate one object, open it and choose Investigate.").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
		if v.startErr != nil {
			feedback.Alert(c, "The investigation did not start", feedback.AlertProps{Type: feedback.Error, Description: v.startErr.Error(), Selectable: true})
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			q := strings.TrimSpace(v.question)
			if action.Button(c.Key("investigate"), "Investigate", action.ButtonProps{
				Variant: action.Primary, Size: theme.Small,
			}).Disabled(q == "" || v.starting).Clicked() {
				a.startInvestigation(aiStart{Question: q, Namespaces: nss})
			}
			if v.starting {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
			}
		})
	})
}

func (a *App) aiRunsCard(c *ui.Context, tk *theme.Tokens) {
	v := a.ai
	if !v.runsLoaded {
		return
	}
	card(c.Key("runs"), tk, "", func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Investigations").Bold().Grow(1)
			finished := 0
			for _, r := range v.runs {
				if !r.running() {
					finished++
				}
			}
			if finished == 0 {
				return
			}
			if v.confirmClear {
				ui.Text(c, "Clear "+plural(finished, "finished investigation", "finished investigations")+"?").FontSize(tk.FontSizeSM)
				if action.Button(c.Key("clear-no"), "Cancel", action.ButtonProps{Size: theme.Small}).Clicked() {
					v.confirmClear = false
				}
				if action.Button(c.Key("clear-yes"), "Clear", action.ButtonProps{Size: theme.Small, Variant: action.Primary}).Disabled(v.clearing).Clicked() {
					a.clearAIHistory()
				}
			} else if action.Button(c.Key("clear"), "Clear history", action.ButtonProps{Size: theme.Small}).Clicked() {
				v.confirmClear = true
			}
		})
		if v.historyDegraded {
			feedback.Alert(c, "Radar cannot save investigations right now, so they will be gone after it restarts", feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
		}
		if v.runsErr != nil {
			feedback.Alert(c, "Could not list the investigations", feedback.AlertProps{Type: feedback.Error, Description: v.runsErr.Error(), Selectable: true})
			return
		}
		if len(v.runs) == 0 {
			ui.Text(c, "No investigations yet.").TextColor(tk.TextSecondary)
			return
		}
		for i, r := range v.runs {
			a.aiRunRow(c.Key(i), tk, r)
		}
	})
}

func (a *App) aiRunRow(c *ui.Context, tk *theme.Tokens, r AIRun) {
	row := ui.ButtonBase(c).Label(r.title()).Column().Gap(4).Padding(8, 10).Radius(tk.BorderRadius).Cursor(ui.CursorPointer)
	if row.Hovered() {
		row.Background(tk.FillTertiary)
	}
	row.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, r.title()).Bold().SingleLine().Grow(1).MinWidth(0)
			runStatusTag(c, r.Status)
		})
		meta := []string{}
		if r.Agent != "" {
			meta = append(meta, r.Agent)
		}
		if r.Context != "" {
			meta = append(meta, r.Context)
		}
		if !r.CreatedAt.IsZero() {
			meta = append(meta, ago(r.CreatedAt))
		}
		ui.Text(c, strings.Join(meta, " · ")).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
		if r.Preview != "" {
			ui.Text(c, r.Preview).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).MaxLines(2)
		}
	})
	if row.Clicked() {
		a.openAIRun(r)
	}
}

func (a *App) aiRunPage(c *ui.Context, tk *theme.Tokens, r *aiRunView) {
	run := r.run
	ui.Row(c).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
		if action.Button(c.Key("ai-back"), "← Investigations", action.ButtonProps{Size: theme.Small}).Clicked() {
			a.closeAIRun()
			a.loadAIRuns()
		}
		ui.Text(c, run.title()).FontSize(18).Bold().SingleLine().Grow(1).MinWidth(0)
		runStatusTag(c, run.Status)
		if run.running() {
			if action.Button(c.Key("ai-stop"), "Stop", action.ButtonProps{Size: theme.Small}).Disabled(r.stopping || run.Status == "stopping").Clicked() {
				a.stopAIRun(r)
			}
		}
	})
	meta := []string{}
	if run.Agent != "" {
		meta = append(meta, run.Agent)
	}
	if run.Profile != "" {
		meta = append(meta, profileLabel(run.Profile))
	}
	if m := orDefault(r.model, run.Model); m != "" {
		meta = append(meta, m)
	}
	if run.Context != "" {
		meta = append(meta, run.Context)
	}
	if run.Name != "" && run.Question != "" {
		meta = append(meta, "asked: "+run.Question)
	}
	ui.Text(c, strings.Join(meta, " · ")).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Selectable()
	if run.ManagedBy != "" {
		ui.Text(c, run.ManagedBy+" manages this object: a change made by hand may be reverted.").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
	}

	ui.Scroll(c.Key("ai-run-scroll")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		ui.Column(c).Gap(16).PaddingY(4).MaxWidth(880).Children(func() {
			if len(r.turns) == 0 && !r.closed {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
					ui.Text(c, "Starting the agent…").TextColor(tk.TextSecondary)
				})
			}
			for i, t := range r.turns {
				a.aiTurnView(c.Key(i), tk, r, t, i == len(r.turns)-1)
			}
			if r.closedMsg != "" {
				feedback.Alert(c, r.closedMsg, feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
			}
		})
	})

	if run.continuable() {
		ui.Column(c).Shrink(0).Gap(8).MaxWidth(880).Children(func() {
			field.TextArea(c.Key("follow-up"), &r.followUp, field.TextAreaProps{Placeholder: "Ask a follow-up question", MinRows: 1, MaxRows: 5}).Label("Follow-up question")
			if r.sendErr != nil {
				feedback.Alert(c, "The question was not sent", feedback.AlertProps{Type: feedback.Error, Description: r.sendErr.Error(), Selectable: true})
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if action.Button(c.Key("ask"), "Ask", action.ButtonProps{
					Variant: action.Primary, Size: theme.Small,
				}).Disabled(strings.TrimSpace(r.followUp) == "" || r.sending).Clicked() {
					a.sendFollowUp(r)
				}
				if r.sending {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				}
			})
		})
	} else if !run.running() && run.ContinueBlockedReason != "" {
		ui.Text(c, run.ContinueBlockedReason).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
	}
}

func (a *App) aiTurnView(c *ui.Context, tk *theme.Tokens, r *aiRunView, t *aiTurn, last bool) {
	ui.Column(c).Gap(10).Children(func() {
		if t.question != "" {
			ui.Column(c).AlignSelf(ui.End).MaxWidth(640).Padding(8, 12).Radius(tk.BorderRadiusLG).
				Background(tk.FillTertiary).Children(func() {
				ui.Text(c, t.question).Selectable()
			})
		}
		if t.apply {
			ui.Text(c, "An Apply turn from the web UI: the agent was asked to make a change.").FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
		}
		for i, it := range t.activity {
			if it.step != nil {
				aiStepRow(c.Key(i), tk, it.step)
				continue
			}
			if th := strings.TrimSpace(it.text.String()); th != "" {
				ui.Column(c.Key(i)).Padding(0, 0, 0, 10).BorderWidth(0, 0, 0, 2).BorderColor(tk.BorderSecondary).Children(func() {
					markdown.Markdown(c, th, markdown.MarkdownProps{FontSize: tk.FontSizeSM, Animated: last && !t.done && i == len(t.activity)-1})
				})
			}
		}
		if !t.done && last && r.run.running() {
			label := "Investigating…"
			switch r.phase {
			case "investigating", "":
				label = "Starting the agent…"
			case "connected":
				label = "Connecting to Radar…"
			}
			if len(t.activity) > 0 {
				label = "Investigating…"
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				ui.Text(c, label).TextColor(tk.TextSecondary)
			})
		}
		if t.err != "" {
			feedback.Alert(c, "The agent stopped", feedback.AlertProps{Type: feedback.Error, Description: t.err, Selectable: true})
		}
		if d := t.diagnosis; d != nil {
			a.aiDiagnosisCard(c, tk, t, d)
		}
	})
}

func aiStepRow(c *ui.Context, tk *theme.Tokens, s *AIStep) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		switch {
		case s.Status == "running":
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
		case s.IsError != nil && *s.IsError:
			ui.Icon(c, lucide.CircleX()).TextColor(tk.Error)
		default:
			ui.Icon(c, lucide.CircleCheck()).TextColor(tk.Success)
		}
		ui.Text(c, describeToolCall(s.Tool, s.Summary)).FontSize(tk.FontSizeSM).SingleLine().Grow(1).MinWidth(0).
			Tooltip(strings.TrimPrefix(s.Tool, "mcp__radar__"))
		if s.Ms > 0 {
			ui.Text(c, fmt.Sprintf("%.1fs", float64(s.Ms)/1000)).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
		}
	})
}

// describeToolCall says what a tool call looks at, from its arguments, as
// the web UI's activity list does; an unknown tool shows its name.
func describeToolCall(tool, args string) string {
	tool = strings.TrimPrefix(tool, "mcp__radar__")
	var a map[string]any
	_ = json.Unmarshal([]byte(args), &a)
	s := func(k string) string { v, _ := a[k].(string); return v }
	target := s("name")
	if target != "" && s("namespace") != "" {
		target = s("namespace") + "/" + target
	}
	kind := s("kind")
	what := func(verb, fallback string) string {
		if target == "" {
			return fallback
		}
		return strings.Join(strings.Fields(verb+" "+kind+" "+target), " ")
	}
	in := ""
	if ns := s("namespace"); ns != "" {
		in = " in " + ns
	}
	switch tool {
	case "diagnose":
		return what("Diagnosing", "Diagnosing")
	case "get_resource":
		return what("Reading", "Reading a resource")
	case "list_resources":
		return "Listing " + orDefault(kind, "resources") + in
	case "get_events":
		return what("Reading events for", "Reading events"+in)
	case "get_pod_logs", "get_workload_logs":
		return what("Reading logs for", "Reading logs")
	case "get_changes":
		return what("Reading recent changes for", "Reading recent changes"+in)
	case "issues":
		return "Listing issues" + in
	case "search":
		if q := s("query"); q != "" {
			return "Searching for “" + q + "”"
		}
		return "Searching"
	case "query_prometheus":
		return "Querying Prometheus"
	case "get_neighborhood":
		return what("Mapping what connects to", "Mapping connections")
	case "get_topology":
		return "Mapping the topology" + in
	case "list_namespaces":
		return "Listing namespaces"
	case "get_helm_release":
		return what("Reading Helm release", "Reading a Helm release")
	case "list_helm_releases":
		return "Listing Helm releases" + in
	}
	if tool == "" {
		return "Tool call"
	}
	return tool
}

func certaintyTone(c string) Tone {
	switch c {
	case "established":
		return ToneHealthy
	case "likely":
		return ToneDegraded
	}
	return ToneNeutral
}

func (a *App) aiDiagnosisCard(c *ui.Context, tk *theme.Tokens, t *aiTurn, d *AIDiagnosis) {
	card(c.Key("diagnosis"), tk, "", func() {
		ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
			ui.Text(c, orDefault(d.Summary, d.RootCause)).Bold().Selectable().Grow(1).MinWidth(0)
			switch {
			case d.Healthy:
				statusTag(c, "Healthy", ToneHealthy)
			case d.Inconclusive:
				statusTag(c, "Inconclusive", ToneDegraded)
			}
			if d.Certainty != "" {
				statusTag(c, d.Certainty, certaintyTone(d.Certainty))
			}
		})
		if d.Summary != "" && d.RootCause != "" && d.RootCause != d.Summary {
			ui.Text(c, d.RootCause).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Selectable()
		}
		list := func(title string, items []string) {
			if len(items) == 0 {
				return
			}
			ui.Column(c.Key(title)).Gap(4).Children(func() {
				ui.Text(c, title).Bold().FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
				for i, s := range items {
					ui.Text(c.Key(i), "• "+s).Selectable()
				}
			})
		}
		list("Not yet resolved", d.Unresolved)
		if len(d.Steps) > 0 {
			ui.Column(c.Key("steps")).Gap(6).Children(func() {
				ui.Text(c, "Next steps").Bold().FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
				for i, s := range d.Steps {
					ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Start).Children(func() {
						if s.Kind != "" {
							display.Tag(c, s.Kind, display.TagProps{Size: theme.Small})
						}
						ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
							ui.Text(c, s.Text).Selectable()
							if s.Precondition != "" {
								ui.Text(c, "When "+s.Precondition).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
							}
						})
					})
				}
			})
		} else {
			list("Next steps", d.Remediation)
		}
		ruled := make([]string, 0, len(d.RuledOut))
		for _, r := range d.RuledOut {
			ruled = append(ruled, r.Hypothesis)
		}
		list("Ruled out", ruled)
		if strings.TrimSpace(d.Report) != "" {
			if t.report == nil {
				t.report = map[string]bool{"report": d.Summary == "" && len(d.Steps) == 0}
			}
			display.Accordion(c.Key("report"), t.report, display.AccordionProps{
				Items: []display.AccordionItem{{Key: "report", Title: "Full report"}},
			}, func(string) {
				markdown.Markdown(c, d.Report, markdown.MarkdownProps{FontSize: tk.FontSizeSM})
			})
		}
	})
}

// aiConsentDialog asks once per agent and profile before Radar runs an agent
// with cluster data, as the server requires.
func (a *App) aiConsentDialog(c *ui.Context, tk *theme.Tokens) {
	cn := a.ai.consent
	if cn == nil {
		return
	}
	open := true
	ui.Modal(c.Key("ai-consent"), &open, func() {
		ui.Column(c).Width(520).Gap(12).Children(func() {
			title := "Run an AI investigation with Radar safeguards?"
			if cn.start.Profile != "safeguarded" {
				title = "Run using your " + cn.label + " setup?"
			}
			ui.Text(c, title).Bold().FontSize(tk.FontSizeLG)
			about := "this object"
			if cn.start.Name == "" {
				about = "the objects it reads"
			}
			body := "This runs your own " + cn.label + " on this machine: no Radar cloud, no API key, no account. " +
				"Radar sends the spec, recent events and pod logs of " + about + " to it, and on to its model provider under your account, not to Radar. " +
				"Transcripts stay in your local Radar history on this machine until cleared."
			ui.Text(c, body).TextColor(tk.TextSecondary)
			if cn.start.Profile == "safeguarded" {
				ui.Text(c, "Radar's investigation tools can only read your cluster.").TextColor(tk.TextSecondary)
			} else {
				feedback.Alert(c, "Radar cannot constrain the agent's other tools or MCP servers. They may read local files, reach the network, and may be able to change your cluster.",
					feedback.AlertProps{Type: feedback.Warning, Variant: feedback.Outlined})
			}
			if cn.err != nil {
				feedback.Alert(c, "Consent was not recorded", feedback.AlertProps{Type: feedback.Error, Description: cn.err.Error(), Selectable: true})
			}
			ui.Row(c).Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(func() {
				if cn.busy {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
				}
				if action.Button(c.Key("cancel"), "Cancel", action.ButtonProps{}).Clicked() {
					a.ai.consent = nil
				}
				label := "Approve & investigate"
				if cn.start.Profile != "safeguarded" {
					label = "Continue with my agent setup"
				}
				if action.Button(c.Key("approve"), label, action.ButtonProps{Variant: action.Primary}).Disabled(cn.busy).Clicked() {
					a.approveConsent()
				}
			})
		})
	})
	if !open && a.ai.consent == cn && !cn.busy {
		a.ai.consent = nil
	}
}

type mcpClient struct {
	name, where, config string
}

func mcpClients(url string) []mcpClient {
	j := func(v any) string {
		b, _ := json.MarshalIndent(v, "", "  ")
		return string(b)
	}
	servers := func(key string) string {
		return j(map[string]any{"mcpServers": map[string]any{"radar": map[string]any{key: url}}})
	}
	return []mcpClient{
		{"Claude Code", "", "claude mcp add --transport http radar " + url},
		{"Codex", "", "codex mcp add radar --url " + url},
		{"Cursor", "~/.cursor/mcp.json", servers("url")},
		{"VS Code (GitHub Copilot)", ".vscode/mcp.json", j(map[string]any{"servers": map[string]any{"radar": map[string]any{"type": "http", "url": url}}})},
		{"GitHub Copilot CLI", "", "copilot mcp add --transport http radar " + url},
		{"OpenCode", "~/.config/opencode/opencode.json", j(map[string]any{"mcp": map[string]any{"radar": map[string]any{"type": "remote", "url": url, "enabled": true}}})},
		{"Claude Desktop", "claude_desktop_config.json", j(map[string]any{"mcpServers": map[string]any{"radar": map[string]any{"command": "npx", "args": []string{"-y", "mcp-remote", url}}}})},
		{"Gemini CLI", "~/.gemini/settings.json", servers("httpUrl")},
		{"Zed", "Zed settings.json", j(map[string]any{"context_servers": map[string]any{"radar": map[string]any{"url": url}}})},
		{"Other clients", "Streamable HTTP", servers("url")},
	}
}

func (a *App) mcpDialogView(c *ui.Context, tk *theme.Tokens) {
	m := a.ai.mcp
	if m == nil || !m.open {
		return
	}
	ui.Modal(c.Key("mcp"), &m.open, func() {
		ui.Column(c).Width(760).Height(620).Gap(12).Children(func() {
			ui.Text(c, "MCP server").Bold().FontSize(tk.FontSizeLG)
			ui.Scroll(c.Key("mcp-scroll")).Grow(1).Basis(0).MinHeight(0).Children(func() {
				ui.Column(c).Gap(14).PaddingX(2).Children(func() {
					a.mcpDialogBody(c, tk, m)
				})
			})
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if action.Button(c.Key("docs"), "Documentation", action.ButtonProps{}).Clicked() && a.OpenURL != nil {
					_ = a.OpenURL("https://github.com/skyhook-io/radar/blob/main/docs/mcp.md")
				}
				if action.Button(c.Key("close"), "Close", action.ButtonProps{Variant: action.Primary}).Clicked() {
					m.open = false
				}
			})
		})
	})
}

func (a *App) mcpDialogBody(c *ui.Context, tk *theme.Tokens, m *mcpDialog) {
	url := a.mcpURL()
	ui.Text(c, "Radar serves a Model Context Protocol (MCP) endpoint, so AI tools can inspect, investigate and operate your cluster through Radar: "+
		"topology, health, deduplicated events and filtered logs rather than raw kubectl output. "+
		"Write tools (restart, scale, sync, apply, drain) are marked as destructive, so your AI tool can ask before running them.").
		TextColor(tk.TextSecondary)
	ui.Text(c, "Endpoint").Bold()
	code.Snippet(c, url, code.SnippetProps{Variant: code.Filled})
	port := a.mcpPort()
	switch {
	case m.pinned || (a.PinnedPort != 0 && a.PinnedPort == port):
		ui.Text(c, fmt.Sprintf("Port %d is saved, so this address stays the same when Radar restarts.", port)).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)
	case a.PinnedPort != 0:
		feedback.Alert(c, fmt.Sprintf("The saved port %d was in use, so Radar listens on %d this time", a.PinnedPort, port), feedback.AlertProps{
			Type: feedback.Warning, Variant: feedback.Outlined,
			Description: "AI tools set up with the saved port cannot reach this Radar until it gets that port back.",
		})
	case a.PinPort != nil:
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "The port changes each time Radar starts. Save it to keep this address.").FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).Grow(1)
			if action.Button(c.Key("pin"), fmt.Sprintf("Keep port %d", port), action.ButtonProps{Size: theme.Small}).Disabled(m.pinning).Clicked() {
				a.pinMCPPort()
			}
		})
	}
	if m.pinErr != nil {
		feedback.Alert(c, "The port was not saved", feedback.AlertProps{Type: feedback.Error, Description: m.pinErr.Error(), Selectable: true})
	}

	ui.Text(c, "Connect your AI tool").Bold()
	clients := mcpClients(url)
	items := make([]display.AccordionItem, len(clients))
	for i, cl := range clients {
		title := cl.name
		if cl.where != "" {
			title += " · " + cl.where
		}
		items[i] = display.AccordionItem{Key: cl.name, Title: title}
	}
	display.Accordion(c.Key("clients"), m.sections, display.AccordionProps{Items: items, Variant: display.AccordionOutlined}, func(key string) {
		for _, cl := range clients {
			if cl.name != key {
				continue
			}
			if strings.Contains(cl.config, "\n") {
				code.Highlighter(c, cl.config, code.HighlighterProps{Language: "json"})
			} else {
				code.Snippet(c, cl.config, code.SnippetProps{Language: "sh"})
			}
		}
	})
	ui.Text(c, "Name Radar in your prompt so the agent uses it rather than kubectl, for example: “Use Radar to find what's broken in my cluster and why.”").
		FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary)

	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "Tools").Bold().Grow(1)
		if m.loaded && m.toolsErr == nil {
			ui.Text(c, plural(len(m.tools), "tool", "tools")).FontSize(tk.FontSizeSM).TextColor(tk.TextTertiary)
		}
	})
	switch {
	case !m.loaded:
		feedback.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
	case m.toolsErr != nil:
		feedback.Alert(c, "Could not list the tools", feedback.AlertProps{Type: feedback.Error, Description: m.toolsErr.Error(), Selectable: true})
	default:
		for i, t := range m.tools {
			ui.Column(c.Key(i)).Gap(4).Padding(8, 10).Radius(tk.BorderRadius).Background(tk.FillQuaternary).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, t.Name).Bold().FontSize(tk.FontSizeSM).Selectable()
					if t.write() {
						statusTag(c, "write", ToneDegraded)
					}
				})
				desc, _, _ := strings.Cut(t.Description, "\n")
				ui.Text(c, desc).FontSize(tk.FontSizeSM).TextColor(tk.TextSecondary).MaxLines(3)
			})
		}
	}
}

// investigateButton starts an investigation of the open object; it shows
// only where investigations can run.
func (a *App) investigateButton(c *ui.Context, d *detailState) {
	if !a.ai.agents.Enabled {
		return
	}
	busy := a.ai.starting
	if action.ActionIcon(c.Key("investigate"), lucide.Sparkles(), action.ActionIconProps{Title: "Investigate with AI"}).Disabled(busy).Clicked() {
		a.startInvestigation(aiStart{Kind: d.item.Kind, Group: d.item.Group, Namespace: d.namespace, Name: d.name})
	}
}
