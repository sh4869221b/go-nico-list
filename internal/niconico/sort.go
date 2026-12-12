package niconico

import (
	"cmp"
	"slices"
	"strings"
)

const maxUint64Text = "18446744073709551615"

// NiconicoSort sorts video IDs by their numeric part in ascending order.
func NiconicoSort(ids []string) {
	// On short inputs the precheck can cost more than it saves.
	if len(ids) >= 32 {
		if eligible, sameWidth := normalVideoIDs(ids); eligible {
			// Small batches are faster with the standard comparison sort.
			switch {
			case len(ids) >= 2048:
				sortLargeVideoIDs(ids, sameWidth)
			case sameWidth:
				slices.Sort(ids)
			default:
				slices.SortFunc(ids, compareNormalVideoIDs)
			}
			return
		}
	}
	slices.SortFunc(ids, func(a, b string) int {
		left := videoIDSortText(a)
		right := videoIDSortText(b)
		if order := cmp.Compare(len(left), len(right)); order != 0 {
			return order
		}
		if order := strings.Compare(left, right); order != 0 {
			return order
		}
		return strings.Compare(a, b)
	})
}

// normalVideoIDs checks for an sm prefix and suffixes that need no normalization.
func normalVideoIDs(ids []string) (eligible, sameWidth bool) {
	width := len(ids[0])
	sameWidth = true
	for _, id := range ids {
		if len(id) < 3 || id[:2] != "sm" || id[2] == '0' {
			return false, false
		}
		if len(id) != width {
			sameWidth = false
		}
	}
	return true, sameWidth
}

// compareNormalVideoIDs orders IDs with a common prefix by width, then text.
func compareNormalVideoIDs(a, b string) int {
	if order := cmp.Compare(len(a), len(b)); order != 0 {
		return order
	}
	return strings.Compare(a, b)
}

// videoIDSortText normalizes the numeric portion when it fits uint64.
func videoIDSortText(id string) string {
	text := id
	if len(id) >= 2 {
		text = id[2:]
	}
	// Only a leading zero can change the sort key.
	if len(text) < 2 || text[0] != '0' {
		return text
	}
	original := text
	for len(text) > 1 && text[0] == '0' {
		text = text[1:]
	}
	for i := 0; i < len(text); i++ {
		if text[i] < '0' || text[i] > '9' {
			return original
		}
	}
	if len(text) > len(maxUint64Text) || len(text) == len(maxUint64Text) && text > maxUint64Text {
		return original
	}
	return text
}

// A single target often arrives in descending order. Keep ordered runs
// linear and avoid shuffling them through every digit.
func sortLargeVideoIDs(ids []string, sameWidth bool) {
	if sameWidth {
		switch {
		case len(ids[0]) > 12:
			slices.Sort(ids)
		case slices.IsSorted(ids):
			return
		case slices.IsSortedFunc(ids, func(a, b string) int { return strings.Compare(b, a) }):
			slices.Reverse(ids)
		default:
			sortVideoIDBuckets(ids, 2)
		}
		return
	}
	if slices.IsSortedFunc(ids, compareNormalVideoIDs) {
		return
	}
	if slices.IsSortedFunc(ids, func(a, b string) int { return compareNormalVideoIDs(b, a) }) {
		slices.Reverse(ids)
		return
	}
	sortVideoIDBuckets(ids, 1)
}

// sortVideoIDBuckets partitions by suffix width first (pos 1), then by
// successive digits. Ten buckets also bound the maximum recursion depth.
func sortVideoIDBuckets(ids []string, pos int) {
	key := func(id string) int {
		if pos == 1 {
			return len(id) - 3
		}
		return int(id[pos] - '0')
	}
	var counts [10]int
	for _, id := range ids {
		d := key(id)
		if d >= len(counts) {
			// Long or non-decimal suffixes still have the same total order.
			slices.SortFunc(ids, compareNormalVideoIDs)
			return
		}
		counts[d]++
	}

	var next [10]int
	for i := 1; i < len(next); i++ {
		next[i] = next[i-1] + counts[i-1]
	}
	start := 0
	for i, count := range counts {
		end := start + count
		// Each swap fills the next free slot of the destination bucket.
		for count < len(ids) && next[i] < end {
			j := next[i]
			d := key(ids[j])
			ids[j], ids[next[d]] = ids[next[d]], ids[j]
			next[d]++
		}
		if count > 1 && pos+1 < len(ids[start]) {
			group := ids[start:end]
			if count < 128 {
				slices.Sort(group)
			} else {
				sortVideoIDBuckets(group, pos+1)
			}
		}
		start = end
	}
}
