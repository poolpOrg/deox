package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"sync"
)

// Report is the record of a run: written as JSON, and committed as the
// baseline the next runs are compared with.
type Report struct {
	Model      string       `json:"model"`
	Commit     string       `json:"commit"`
	Date       string       `json:"date"`
	PageBytes  int          `json:"page_bytes"`
	PageTokens int          `json:"page_tokens"` // by the API's counter; 0 when it could not count
	Tries      int          `json:"tries"`
	Modes      []ModeReport `json:"modes"`
}

// ModeReport is the results of one mode.
type ModeReport struct {
	Mode         string         `json:"mode"`
	Tasks        int            `json:"tasks"`
	Passed       int            `json:"passed"` // the tasks passed at most of their tries
	InputTokens  int            `json:"input_tokens"`
	OutputTokens int            `json:"output_tokens"`
	Errors       map[string]int `json:"errors,omitempty"` // over every try, by message
	Results      []TaskResult   `json:"results"`
}

// TaskResult is one task's tries in a mode.
type TaskResult struct {
	Task   string `json:"task"`
	Passed bool   `json:"passed"`
	Tries  []Try  `json:"tries"`
}

// Tokens is what the mode cost, input and output.
func (m ModeReport) Tokens() int { return m.InputTokens + m.OutputTokens }

// Evaluate runs every task in every mode, tries times each, parallel
// tries at once, and summarises. A task passes when more than half of
// its tries pass.
func Evaluate(a *Agent, tasks []Task, modes []string, tries, parallel int, progress io.Writer) (*Report, error) {
	r := &Report{Model: a.Client.Model, PageBytes: len(a.Page), Tries: tries}
	type job struct{ mode, task, try int }
	results := make([][][]Try, len(modes))
	var jobs []job
	for m := range modes {
		results[m] = make([][]Try, len(tasks))
		for t := range tasks {
			results[m][t] = make([]Try, tries)
			for i := 0; i < tries; i++ {
				jobs = append(jobs, job{m, t, i})
			}
		}
	}
	if parallel < 1 {
		parallel = 1
	}
	var (
		mu       sync.Mutex
		firstErr error
		wg       sync.WaitGroup
		sem      = make(chan struct{}, parallel)
	)
	for _, j := range jobs {
		wg.Add(1)
		sem <- struct{}{}
		go func(j job) {
			defer wg.Done()
			defer func() { <-sem }()
			mu.Lock()
			stop := firstErr != nil
			mu.Unlock()
			if stop {
				return
			}
			try, err := a.Attempt(tasks[j.task], modes[j.mode])
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("%s, %s: %w", tasks[j.task].Name, modes[j.mode], err)
				}
				return
			}
			results[j.mode][j.task][j.try] = try
			if progress != nil {
				status := "pass"
				if !try.Pass {
					status = "fail"
				}
				fmt.Fprintf(progress, "%-8s %-16s try %d: %s, %d turns, %d tokens\n", modes[j.mode], tasks[j.task].Name, j.try+1, status, try.Turns, try.InputTokens+try.OutputTokens)
			}
		}(j)
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	for m, mode := range modes {
		mr := ModeReport{Mode: mode, Tasks: len(tasks), Errors: map[string]int{}}
		for t, task := range tasks {
			tr := TaskResult{Task: task.Name, Tries: results[m][t]}
			passed := 0
			for _, try := range tr.Tries {
				if try.Pass {
					passed++
				}
				mr.InputTokens += try.InputTokens
				mr.OutputTokens += try.OutputTokens
				for k, n := range try.Errors {
					mr.Errors[k] += n
				}
			}
			tr.Passed = 2*passed > tries
			if tr.Passed {
				mr.Passed++
			}
			mr.Results = append(mr.Results, tr)
		}
		r.Modes = append(r.Modes, mr)
	}
	return r, nil
}

// The margins of the comparison with the baseline: a run fails when
// fewer tasks pass than the baseline less passMargin, or when it costs
// more than tokenMargin times the baseline's tokens.
const (
	passMargin  = 2
	tokenMargin = 1.2
)

// Compare holds cur to base, mode by mode: what fails the run, and what
// is better and is a reason to raise the baseline.
func Compare(base, cur *Report) (drops, gains []string) {
	if base.Model != cur.Model {
		return nil, []string{fmt.Sprintf("the baseline is of %s and this run of %s: not compared", base.Model, cur.Model)}
	}
	for _, c := range cur.Modes {
		var b *ModeReport
		for i := range base.Modes {
			if base.Modes[i].Mode == c.Mode {
				b = &base.Modes[i]
			}
		}
		if b == nil {
			gains = append(gains, fmt.Sprintf("%s: no baseline", c.Mode))
			continue
		}
		switch {
		case c.Passed < b.Passed-passMargin:
			drops = append(drops, fmt.Sprintf("%s: %d tasks pass, the baseline %d", c.Mode, c.Passed, b.Passed))
		case c.Passed > b.Passed:
			gains = append(gains, fmt.Sprintf("%s: %d tasks pass, the baseline %d", c.Mode, c.Passed, b.Passed))
		}
		switch {
		case float64(c.Tokens()) > tokenMargin*float64(b.Tokens()):
			drops = append(drops, fmt.Sprintf("%s: %d tokens, the baseline %d", c.Mode, c.Tokens(), b.Tokens()))
		case c.Tokens() < b.Tokens():
			gains = append(gains, fmt.Sprintf("%s: %d tokens, the baseline %d", c.Mode, c.Tokens(), b.Tokens()))
		}
	}
	return drops, gains
}

// Table writes the short form of r: a line per task, then the totals
// and the errors met most.
func (r *Report) Table(w io.Writer) {
	fmt.Fprintf(w, "model %s, commit %s, page %d bytes, %d tokens, %d tries a task\n", r.Model, r.Commit, r.PageBytes, r.PageTokens, r.Tries)
	for _, m := range r.Modes {
		fmt.Fprintf(w, "\n%s\n", m.Mode)
		for _, t := range m.Results {
			passed, tokens := 0, 0
			for _, try := range t.Tries {
				if try.Pass {
					passed++
				}
				tokens += try.InputTokens + try.OutputTokens
			}
			status := "ok  "
			if !t.Passed {
				status = "FAIL"
			}
			fmt.Fprintf(w, "  %s %-16s %d/%d  %8d tokens\n", status, t.Task, passed, len(t.Tries), tokens)
		}
		fmt.Fprintf(w, "  %d of %d tasks pass, %d input and %d output tokens\n", m.Passed, m.Tasks, m.InputTokens, m.OutputTokens)
		keys := make([]string, 0, len(m.Errors))
		for k := range m.Errors {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if m.Errors[keys[i]] != m.Errors[keys[j]] {
				return m.Errors[keys[i]] > m.Errors[keys[j]]
			}
			return keys[i] < keys[j]
		})
		for i, k := range keys {
			if i == 10 {
				break
			}
			fmt.Fprintf(w, "  %4d  %s\n", m.Errors[k], k)
		}
	}
}

// ReadReport reads a report written by WriteReport.
func ReadReport(path string) (*Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r Report
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &r, nil
}

// WriteReport writes r as indented JSON.
func WriteReport(path string, r *Report) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}
