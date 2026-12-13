package chromium

import (
	"strings"
)

const inventory = `(() => {
 const rows=[]
 for (const row of document.querySelectorAll('tr,[role=row]')) {
   const r=row.getBoundingClientRect()
   if(r.bottom<0||r.top>innerHeight||!row.checkVisibility({opacityProperty:true,visibilityProperty:true}))continue
   const cells=[...row.querySelectorAll('td,th,[role=cell],[role=gridcell],[role=columnheader]')].slice(0,12)
   const text=cells.map(cell=>cell.innerText.trim().slice(0,160)).join(' | ')
   if(!text)continue
   rows.push({key:(row.getAttribute('data-row-id')||row.id||text).slice(0,512),text})
   if(rows.length===80)break
 }
 return {origin:location.origin,generation:String(performance.timeOrigin)+'|'+location.href.slice(0,4096),rows}
})()`

type pageRows struct {
	Origin, Generation string
	Rows               []struct{ Key, Text string }
}
type records struct {
	document string
	seen     map[string]string
	last     []string
	unstable bool
}

// Extract only visible cells. Never infer inventory completeness from a
// virtualized DOM. Conflicting IDs and order changes are explicit.
func (r *records) extract(doc string, page pageRows) string {
	if r.document != doc || r.seen == nil {
		*r = records{document: doc, seen: map[string]string{}}
	}
	prev := map[string]int{}
	for i, k := range r.last {
		prev[k] = i
	}
	var next, lines []string
	last, size := -1, 0
	for _, row := range page.Rows {
		if row.Key == "" {
			continue
		}
		if idx, ok := prev[row.Key]; ok {
			if idx < last {
				r.unstable = true
			}
			last = idx
		}
		text := strings.Join(strings.Fields(row.Text), " ")
		if old, ok := r.seen[row.Key]; ok {
			if old == text {
				next = append(next, row.Key)
				continue
			}
			r.unstable = true
		}
		if len(r.seen) >= 512 || size+len(text) > 7600 {
			r.unstable = true
			break
		}
		lines = append(lines, text)
		size += len(text) + 1
		r.seen[row.Key] = text
		next = append(next, row.Key)
	}
	r.last = next
	note := "[partial: new or changed visible rows only]"
	if r.unstable {
		note = "[partial: ordering, values or coverage changed; recheck source]"
	}
	return note + "\n" + strings.Join(lines, "\n")
}
