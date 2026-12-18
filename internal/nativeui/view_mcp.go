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
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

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
	// The modal adds its own padding around this column; leave room for it so a
	// narrow window does not clip the dialog.
	w, h := c.Size()
	ui.Modal(c.Key("mcp"), &m.open, func() {
		ui.Column(c).Width(min(760, w-96)).Height(min(620, h-120)).Gap(12).Children(func() {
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
	a.mcpCloudLine(c, a.pal(), func() bool { m.open = false; return true })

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
