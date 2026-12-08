package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/wikczerski/whaletui/internal/ui/handlers"
)

const workflowPageName = "docker-workflow"
const workflowOutputLimit = 256 << 10

type dashboardWorkflowService interface {
	RunWorkflow(context.Context, []string, io.Reader, io.Writer, io.Writer) error
	ListContexts(context.Context, io.Writer) error
	RunVolumeWorkflow(context.Context, string, string, string, io.Writer) error
}

type workflowPage struct {
	ui        *UI
	ctx       context.Context
	cancel    context.CancelFunc
	body      *tview.Flex
	output    *tview.TextView
	footer    *tview.TextView
	follow    bool
	refresh   func()
	back      func()
	closePage func()
}

func (ui *UI) OpenWorkflow(workflow handlers.Workflow) {
	if workflow.Confirm {
		message := "Run " + workflow.Title + " on the connected Docker engine?"
		if workflow.VolumeAction == "restore" {
			message = fmt.Sprintf("Restore %q into %q? Matching files may be overwritten.", workflow.File, workflow.Volume)
		}
		ui.ShowConfirm(message, func(yes bool) {
			if yes {
				ui.startWorkflow(workflow)
			}
		})
		return
	}
	ui.startWorkflow(workflow)
}

func (ui *UI) startWorkflow(workflow handlers.Workflow) {
	page := ui.newWorkflowPage(workflow.Title)
	if workflow.View == "help" {
		page.showWorkflowHelp()
		return
	}
	if workflow.Context != "" {
		if ui.switchDockerContext == nil {
			page.finish("Docker context switching is unavailable.")
			return
		}
		page.output.SetText("Connecting to " + workflow.Context + "…")
		ui.switchDockerContext(page.ctx, workflow.Context, func(err error) {
			ui.QueueReadResult(func() {
				if page.ctx.Err() == nil {
					page.finish(err.Error())
				}
			})
		})
		return
	}
	service, ok := ui.GetServices().(dashboardWorkflowService)
	if !ok {
		page.finish("Docker workflows are unavailable.")
		return
	}
	switch workflow.View {
	case "compose-projects", "compose-services":
		page.refresh = func() { page.open(workflow) }
		if workflow.View == "compose-services" {
			page.back = func() { page.openCompose(nil, "projects") }
		}
	}
	go page.run(workflow, service)
}

// SetDockerContextSwitcher installs the session-level context transition handler.
func (ui *UI) SetDockerContextSwitcher(switcher func(context.Context, string, func(error))) {
	ui.switchDockerContext = switcher
}

func (ui *UI) newWorkflowPage(title string) *workflowPage {
	ctx, cancel := context.WithCancel(ui.ReadContext())
	output := tview.NewTextView().SetScrollable(true).SetWrap(false)
	output.SetText("Running…")
	footer := tview.NewTextView().SetText("Esc  Close and cancel   End  Follow output")
	body := tview.NewFlex().SetDirection(tview.FlexRow)
	body.SetBorder(true).SetTitle(" " + title + " ")
	body.AddItem(output, 0, 1, true).AddItem(footer, 1, 0, false)
	page := &workflowPage{ui: ui, ctx: ctx, cancel: cancel, body: body, output: output, footer: footer, follow: true}
	body.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyEscape, tcell.KeyCtrlC:
			page.close()
			return nil
		case tcell.KeyF5:
			if page.refresh != nil {
				page.refresh()
				return nil
			}
		case tcell.KeyBackspace, tcell.KeyBackspace2:
			if page.back != nil {
				page.back()
				return nil
			}
		case tcell.KeyUp, tcell.KeyPgUp, tcell.KeyHome:
			page.follow = false
		case tcell.KeyEnd:
			page.follow = true
		}
		return event
	})
	page.closePage = ui.openShortcutPage(workflowPageName, body)
	ui.app.SetFocus(output)
	return page
}

func (page *workflowPage) close() {
	page.cancel()
	page.closePage()
	page.ui.RefreshCurrentTable()
}

func (page *workflowPage) finish(message string) {
	if page.body.GetItem(0) != page.output {
		page.body.Clear().AddItem(page.output, 0, 1, true).AddItem(page.footer, 1, 0, false)
		page.ui.app.SetFocus(page.output)
	}
	page.output.SetText(cleanWorkflowOutput(message)).ScrollToBeginning()
	footer := "Esc  Close"
	if page.refresh != nil {
		footer = "F5  Refresh   " + footer
	}
	if page.back != nil {
		footer = "Backspace  Projects   " + footer
	}
	page.footer.SetText(footer)
}

func (page *workflowPage) run(workflow handlers.Workflow, service dashboardWorkflowService) {
	var output, diagnostics, related workflowOutput
	done := make(chan error, 1)
	go func() {
		switch {
		case workflow.View == "contexts":
			done <- service.ListContexts(page.ctx, &output)
		case workflow.VolumeAction != "":
			done <- service.RunVolumeWorkflow(page.ctx, workflow.VolumeAction, workflow.Volume, workflow.File, &output)
		case workflow.View == "compose-projects":
			err := service.RunWorkflow(page.ctx, workflow.Args, nil, &output, &diagnostics)
			if err == nil {
				err = service.RunWorkflow(page.ctx, []string{
					"container", "ls", "--all", "--filter", "label=com.docker.compose.project",
					"--format", `{{.Label "com.docker.compose.project"}}`,
				}, nil, &related, &diagnostics)
			}
			done <- err
		case workflow.View == "compose-services":
			err := service.RunWorkflow(page.ctx, workflow.Args, nil, &output, &diagnostics)
			if err == nil {
				command := append([]string{"compose"}, workflow.Compose...)
				command = append(command, "config", "--services")
				// Listing existing containers still works when the Compose file is unavailable.
				if err := service.RunWorkflow(page.ctx, command, nil, &related, io.Discard); err != nil {
					related = workflowOutput{}
				}
			}
			done <- err
		case workflow.View != "":
			done <- service.RunWorkflow(page.ctx, workflow.Args, nil, &output, &diagnostics)
		default:
			done <- service.RunWorkflow(page.ctx, workflow.Args, nil, &output, &output)
		}
	}()
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	var displayed uint64
	for {
		select {
		case <-page.ctx.Done():
			return
		case <-ticker.C:
			if workflow.View != "" {
				continue
			}
			value, revision, truncated := output.snapshot()
			if revision != displayed {
				displayed = revision
				page.updateOutput(value, truncated, false)
			}
		case err := <-done:
			value, _, truncated := output.snapshot()
			if workflow.View == "" {
				if err != nil {
					value += "\n" + err.Error()
				} else if value == "" {
					value = "Completed."
				}
				page.updateOutput(value, truncated, true)
				return
			}
			extra, _, extraTruncated := related.snapshot()
			if err == nil && (truncated || extraTruncated) {
				err = errors.New("Docker returned more rows than can be displayed")
			}
			detail, _, _ := diagnostics.snapshot()
			page.ui.QueueReadResult(func() {
				if page.ctx.Err() != nil {
					return
				}
				if err != nil {
					page.finish(strings.TrimSpace(value + "\n" + detail + "\n" + err.Error()))
					return
				}
				page.showWorkflowTable(workflow, value, extra)
			})
			return
		}
	}
}

func (page *workflowPage) updateOutput(value string, truncated, finished bool) {
	value = cleanWorkflowOutput(value)
	if truncated {
		value = "Earlier output omitted\n\n" + value
	}
	page.ui.QueueReadResult(func() {
		if page.ctx.Err() != nil {
			return
		}
		row, column := page.output.GetScrollOffset()
		page.output.SetText(value)
		if page.follow {
			page.output.ScrollToEnd()
		} else {
			page.output.ScrollTo(row, column)
		}
		if finished {
			page.footer.SetText("Esc  Close   End  Latest output")
		}
	})
}

func cleanWorkflowOutput(value string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\r':
			return '\n'
		case unicode.IsControl(r) && r != '\n' && r != '\t':
			return -1
		default:
			return r
		}
	}, strings.ReplaceAll(value, "\r\n", "\n"))
}

type workflowOutput struct {
	mu        sync.Mutex
	data      []byte
	revision  uint64
	truncated bool
}

func (output *workflowOutput) Write(value []byte) (int, error) {
	output.mu.Lock()
	defer output.mu.Unlock()
	length := len(value)
	if length >= workflowOutputLimit {
		output.truncated = output.truncated || len(output.data) > 0 || length > workflowOutputLimit
		output.data = append(output.data[:0], value[length-workflowOutputLimit:]...)
	} else {
		if excess := len(output.data) + length - workflowOutputLimit; excess > 0 {
			output.truncated = true
			output.data = output.data[:copy(output.data, output.data[excess:])]
		}
		output.data = append(output.data, value...)
	}
	output.revision++
	return length, nil
}

func (output *workflowOutput) snapshot() (string, uint64, bool) {
	output.mu.Lock()
	defer output.mu.Unlock()
	return string(output.data), output.revision, output.truncated
}
