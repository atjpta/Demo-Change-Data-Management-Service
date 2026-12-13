package cdms

import (
	"fmt"
	"strings"
	"time"
)

type Source string

const (
	SourceWebhook Source = "webhook"
	SourceUpload  Source = "upload"
	SourceFetch   Source = "fetch"
)

type Record[T any] struct {
	Source    Source
	SourceRef string
	ChangedAt time.Time
	Data      T

	SourceErrors []string
}

type Action string

const (
	ActionCreated   Action = "created"
	ActionUpdated   Action = "updated"
	ActionUnchanged Action = "unchanged"
	ActionStale     Action = "stale"
	ActionDuplicate Action = "duplicate"
	ActionInvalid   Action = "invalid"
	ActionFailed    Action = "failed"
)

type Outcome struct {
	Key    string
	Action Action
	Errors []string
}

type Report struct {
	Outcomes []Outcome
}

func (report Report) Count(action Action) int {
	count := 0
	for _, outcome := range report.Outcomes {
		if outcome.Action == action {
			count++
		}
	}
	return count
}

func (report Report) String() string {
	totals := Totals{}
	totals.Add(report)
	return totals.String()
}

type Totals map[Action]int

func (totals Totals) Add(report Report) {
	for _, outcome := range report.Outcomes {
		totals[outcome.Action]++
	}
}

func (totals Totals) String() string {
	actions := []Action{ActionCreated, ActionUpdated, ActionUnchanged, ActionStale, ActionDuplicate, ActionInvalid, ActionFailed}
	parts := make([]string, 0, len(actions))
	for _, action := range actions {
		parts = append(parts, fmt.Sprintf("%s=%d", action, totals[action]))
	}
	return strings.Join(parts, " ")
}
