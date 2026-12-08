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

const (
	workflowPageName    = "docker-workflow"
	workflowOutputLimit = 256 << 10
)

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
	closePage func()
}

func (ui *UI) OpenWorkflow(workflow handlers.Workflow) {
	if workflow.Confirm {
		message := "Run " + workflow.Title + " on the connected Docker engine?"
		if workflow.VolumeAction == "restore" {
			message = fmt.Sprintf(
				"Restore %q into %q? Matching files may be overwritten.",
				workflow.File,
				workflow.Volume,
			)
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
	page := &workflowPage{
		ui:     ui,
		ctx:    ctx,
		cancel: cancel,
		body:   body,
		output: output,
		footer: footer,
		follow: true,
	}
	body.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyEscape, tcell.KeyCtrlC:
			page.close()
			return nil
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
	page.footer.SetText("Esc  Close")
}

func (page *workflowPage) run(workflow handlers.Workflow, service dashboardWorkflowService) {
	var output, diagnostics, declaredServices workflowOutput
	done := make(chan error, 1)
	go func() { done <- page.runWorkflowCommand(workflow, service, &output, &diagnostics, &declaredServices) }()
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
			page.finishWorkflow(workflow, &output, &diagnostics, &declaredServices, err)
			return
		}
	}
}

func (page *workflowPage) runWorkflowCommand(
	workflow handlers.Workflow,
	service dashboardWorkflowService,
	output, diagnostics, declaredServices *workflowOutput,
) error {
	switch {
	case workflow.View == "contexts":
		return service.ListContexts(page.ctx, output)
	case workflow.VolumeAction != "":
		return service.RunVolumeWorkflow(
			page.ctx,
			workflow.VolumeAction,
			workflow.Volume,
			workflow.File,
			output,
		)
	case workflow.View == "compose-services":
		if err := service.RunWorkflow(
			page.ctx,
			workflow.Args,
			nil,
			output,
			diagnostics,
		); err != nil {
			return err
		}
		command := append([]string{"compose"}, workflow.Compose...)
		command = append(command, "config", "--services")
		// Containers can still be listed without the Compose file.
		if err := service.RunWorkflow(
			page.ctx,
			command,
			nil,
			declaredServices,
			io.Discard,
		); err != nil {
			*declaredServices = workflowOutput{}
		}
		return nil
	case workflow.View != "":
		return service.RunWorkflow(page.ctx, workflow.Args, nil, output, diagnostics)
	default:
		return service.RunWorkflow(page.ctx, workflow.Args, nil, output, output)
	}
}

func (page *workflowPage) finishWorkflow(
	workflow handlers.Workflow,
	output, diagnostics, declaredServices *workflowOutput,
	err error,
) {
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
	if err == nil && truncated {
		err = errors.New("too many rows returned by Docker")
	}
	detail, _, _ := diagnostics.snapshot()
	declared, _, _ := declaredServices.snapshot()
	page.ui.QueueReadResult(func() {
		if page.ctx.Err() != nil {
			return
		}
		if err != nil {
			page.finish(strings.TrimSpace(value + "\n" + detail + "\n" + err.Error()))
			return
		}
		page.showWorkflowTable(workflow, value, declared)
	})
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
