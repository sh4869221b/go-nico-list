package cmd

import (
	"encoding/json/v2"
	"io"
	"sort"
	"strings"
)

// jsonInputs summarizes input counts for JSON output.
type jsonInputs struct {
	Total   int64 `json:"total"`
	Valid   int64 `json:"valid"`
	Invalid int64 `json:"invalid"`
}

// targetResult captures per-input-target results for JSON output.
type targetResult struct {
	Order int      `json:"-"`
	Type  string   `json:"type"`
	ID    string   `json:"id"`
	Items []string `json:"items"`
	Error string   `json:"error"`
}

// jsonOutputPayload defines the JSON output schema.
type jsonOutputPayload struct {
	Inputs      jsonInputs     `json:"inputs"`
	Invalid     []string       `json:"invalid"`
	Targets     []targetResult `json:"targets"`
	Errors      []string       `json:"errors"`
	OutputCount int            `json:"output_count"`
	Items       []string       `json:"items"`
}

// writeJSON writes the report and counts its items once the full object reaches stdout.
func (b *bufferedOutput) writeJSON(out io.Writer, inputs jsonInputs, items []string) outputWriteResult {
	sortTargetResults(b.targets)
	payload := jsonOutputPayload{
		Inputs:      inputs,
		Invalid:     b.invalidInputs,
		Targets:     b.targets,
		Errors:      b.errors,
		OutputCount: len(items),
		Items:       items,
	}
	// Encode before writing so invalid strings cannot leave a partial JSON object.
	encoded, err := json.Marshal(&payload)
	if err != nil {
		return outputWriteResult{err: err}
	}
	n, err := out.Write(append(encoded, '\n'))
	if n < len(encoded)+1 && err == nil {
		err = io.ErrShortWrite
	}
	written, err := flushOutput(out, int64(n), err)
	result := outputWriteResult{err: err}
	if written >= int64(len(encoded)) {
		result.count = len(items)
	}
	return result
}

// sortTargetResults sorts target results by type and numeric id in ascending order.
func sortTargetResults(results []targetResult) {
	if len(results) > 1 {
		sort.Sort(byTarget(results))
	}
}

type byTarget []targetResult

func (r byTarget) Len() int      { return len(r) }
func (r byTarget) Swap(i, j int) { r[i], r[j] = r[j], r[i] }
func (r byTarget) Less(i, j int) bool {
	a, b := &r[i], &r[j]
	if a.Type != b.Type {
		return a.Type < b.Type
	}
	// Parsed target IDs are decimal strings of at most twelve digits.
	left, right := strings.TrimLeft(a.ID, "0"), strings.TrimLeft(b.ID, "0")
	if len(left) != len(right) {
		return len(left) < len(right)
	}
	if order := strings.Compare(left, right); order != 0 {
		return order < 0
	}
	if a.ID != b.ID {
		return a.ID < b.ID
	}
	return a.Error < b.Error
}

// flattenTargetItems collects IDs into independent storage for sorting and deduplication.
func flattenTargetItems(results []targetResult, itemCount int, inputOrder bool) []string {
	items := make([]string, 0, itemCount)
	if inputOrder {
		// Every admitted target has one result and a contiguous input position.
		ordered := make([][]string, len(results))
		for _, result := range results {
			ordered[result.Order] = result.Items
		}
		for _, batch := range ordered {
			items = append(items, batch...)
		}
		return items
	}
	for _, result := range results {
		items = append(items, result.Items...)
	}
	return items
}
