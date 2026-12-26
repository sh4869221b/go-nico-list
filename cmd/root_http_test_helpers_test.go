package cmd

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type httpCommandOutputMode struct {
	name     string
	json     bool
	noSort   bool
	url      bool
	adaptive bool
}

var lineAndJSONOutputModes = []httpCommandOutputMode{
	{name: "sorted"},
	{name: "no-sort", noSort: true},
	{name: "json", json: true},
}

var httpCommandOutputModes = []httpCommandOutputMode{
	{name: "line"},
	{name: "unordered", noSort: true},
	{name: "json", json: true},
	{name: "json_input_order", json: true, noSort: true},
}

// Include both policies without conflating HTTP policy with stdout mode.
func httpCommandAdmissionModes() []httpCommandOutputMode {
	modes := make([]httpCommandOutputMode, 0, 2*len(httpCommandOutputModes))
	for _, mode := range httpCommandOutputModes {
		fixed := mode
		fixed.name += "/fixed"
		adaptive := mode
		adaptive.name += "/adaptive"
		adaptive.adaptive = true
		modes = append(modes, fixed, adaptive)
	}
	return modes
}

func assertHTTPCommandIDs(tb testing.TB, output string, mode httpCommandOutputMode, want []string) {
	tb.Helper()
	var got []string
	if mode.json {
		var payload jsonOutputPayload
		if err := json.Unmarshal([]byte(output), &payload); err != nil {
			tb.Fatalf("decode stdout JSON: %v: %q", err, output)
		}
		if payload.OutputCount != len(want) {
			tb.Fatalf("output_count=%d, want %d", payload.OutputCount, len(want))
		}
		got = payload.Items
	} else if output != "" {
		if !strings.HasSuffix(output, "\n") {
			tb.Fatalf("line output has no trailing newline: %q", output)
		}
		got = strings.Split(strings.TrimSuffix(output, "\n"), "\n")
		for i, id := range got {
			if mode.url {
				if !strings.HasPrefix(id, nicoWatchURLPrefix) {
					tb.Fatalf("URL output missing prefix: %q", id)
				}
				got[i] = strings.TrimPrefix(id, nicoWatchURLPrefix)
			}
		}
	}
	got, want = slices.Clone(got), slices.Clone(want)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		tb.Fatalf("output ID multiset mismatch:\n got %v\nwant %v", got, want)
	}
}

func newHTTPCommandFixture(tb testing.TB, pages, itemsPerPage int) (*httptest.Server, []string, []string) {
	tb.Helper()
	fixture, args, want := httpCommandFixture(pages, itemsPerPage)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, ok := fixture[r.URL.Path+"?page="+r.URL.Query().Get("page")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, payload)
	}))
	tb.Cleanup(server.Close)
	return server, args, want
}

func httpCommandFixture(pages, itemsPerPage int) (map[string]string, []string, []string) {
	fixture := make(map[string]string)
	var args, want []string
	for target, path := range []string{"/users/1/videos", "/mylists/847130", "/users/2/videos"} {
		if target == 1 {
			args = append(args, "nicovideo.jp/mylist/847130")
		} else {
			args = append(args, "nicovideo.jp/user/"+strconv.Itoa(target/2+1))
		}
		for page := 1; page <= pages; page++ {
			ids := make([]string, itemsPerPage)
			for item := range ids {
				ids[item] = "sm" + strconv.Itoa(2+(target*pages+page-1)*itemsPerPage+itemsPerPage-item)
			}
			// Repeated IDs exercise preservation and dedupe across targets/pages.
			ids[len(ids)-1] = "sm1"
			want = append(want, ids...)
			fixture[path+"?page="+strconv.Itoa(page)] = httpCommandPagePayload(target == 1, pages*100, ids)
		}
	}
	return fixture, args, want
}

func httpCommandPagePayload(mylist bool, total int, ids []string) string {
	var b strings.Builder
	if mylist {
		fmt.Fprintf(&b, `{"meta":{"status":200},"data":{"mylist":{"totalCount":%d,"items":[`, total)
	} else {
		fmt.Fprintf(&b, `{"meta":{"status":200},"data":{"totalCount":%d,"items":[`, total)
	}
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		key := "essential"
		if mylist {
			key = "video"
		}
		fmt.Fprintf(&b, `{"%s":{"id":"%s","registeredAt":"2024-01-02T03:04:05Z","count":{"comment":12}}}`, key, id)
	}
	b.WriteString(`]}}`)
	if mylist {
		b.WriteByte('}')
	}
	return b.String()
}
