package projects

import (
	"context"
	"strconv"
	"strings"
)

// Check the blob type and size first, then read small groups. The number of
// Git processes stays bounded even when every visible row has different blobs.
func (g *gitWorkspace) checkStatusBlobs(ctx context.Context, porcelain string) (map[string]bool, error) {
	checked := map[string]bool{}
	var ids []string
	rows := 0
	for _, rec := range strings.Split(porcelain, "\x00") {
		if rec == "" || strings.HasPrefix(rec, "# ") {
			continue
		}
		rows++
		if rows > 200 {
			break
		}
		f := strings.SplitN(rec, " ", 9)
		if len(f) != 9 || f[0] != "1" || !editorPath(f[8], false) {
			continue
		}
		for _, id := range f[6:8] {
			if !validOID(id) || strings.Trim(id, "0") == "" {
				continue
			}
			if _, seen := checked[id]; seen {
				continue
			}
			checked[id] = false
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return checked, nil
	}
	info, e := g.runInput(ctx, true, false, 128<<10, strings.Join(ids, "\n")+"\n", "cat-file", "--batch-check")
	if e != nil {
		return nil, e
	}
	sizes := map[string]int{}
	var pending []string
	for _, line := range strings.Split(info, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[1] != "blob" {
			continue
		}
		size, e := strconv.Atoi(fields[2])
		if _, requested := checked[fields[0]]; requested && e == nil && size >= 0 && size <= MaxDocumentBytes {
			sizes[fields[0]] = size
			pending = append(pending, fields[0])
		}
	}
	for len(pending) > 0 {
		count := 0
		limit := 0
		for count < len(pending) && limit < 4<<20 {
			limit += sizes[pending[count]] + 100
			count++
		}
		batch := pending[:count]
		pending = pending[count:]
		data, e := g.runInput(ctx, true, false, limit, strings.Join(batch, "\n")+"\n", "cat-file", "--batch")
		if e != nil {
			return nil, e
		}
		for _, id := range batch {
			header, content, ok := strings.Cut(data, "\n")
			n := sizes[id]
			if !ok || header != id+" blob "+strconv.Itoa(n) || len(content) <= n || content[n] != '\n' {
				return nil, errGitLayout
			}
			checked[id] = validText(content[:n])
			data = content[n+1:]
		}
	}
	return checked, nil
}
