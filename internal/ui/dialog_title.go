package ui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/mrcne/wrikery/internal/store"
)

type submitTitleMsg struct{ taskID, title string }

type titleDialog struct {
	taskID  string
	was     string
	input   textinput.Model
	errText string
}

func newTitleDialog(task store.Task, width int) (titleDialog, tea.Cmd) {
	in := newInput()
	in.Prompt = ""
	in.SetValue(task.Title)
	in.SetWidth(width - 4)
	in.CursorEnd()
	return titleDialog{taskID: task.ID, was: task.Title, input: in}, in.Focus()
}

func (d titleDialog) Update(msg tea.KeyPressMsg) (dialog, tea.Cmd) {
	if msg.String() == "enter" {
		// Only the ends are trimmed, spaces inside a title are the user's own and folding them would queue a write nobody asked for.
		title := strings.TrimSpace(d.input.Value())
		if title == "" {
			d.errText = "a title cannot be empty"
			return d, nil
		}
		if title == d.was {
			return d, intent(closeDialogMsg{})
		}
		return d, tea.Batch(intent(submitTitleMsg{taskID: d.taskID, title: title}), intent(closeDialogMsg{}))
	}
	return d.typed(msg)
}

func (d titleDialog) typed(msg tea.Msg) (dialog, tea.Cmd) {
	d.errText = ""
	var cmd tea.Cmd
	d.input, cmd = d.input.Update(msg)
	return d, cmd
}

func (d titleDialog) View(th Theme, width, height int) string {
	hint := lipgloss.NewStyle().Foreground(th.Muted).Render("enter saves   esc cancels")
	if d.errText != "" {
		hint = th.errorLine(d.errText, width-2)
	}
	body := d.input.View() + "\n\n" + hint
	return th.box("Title", body, width, lipgloss.Height(body)+2, true)
}
