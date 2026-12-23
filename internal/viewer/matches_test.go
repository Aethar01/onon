package viewer

import "testing"

func TestLinesOfMatchesReadLastAreFiltered(t *testing.T) {
	view := &uiView{rows: []uiRow{{}}, filtered: uiRowFilter{rows: []uiRow{{}}}}
	loader := &matchContextLoader{view: view, stop: make(chan struct{}), updates: make(chan []matchContextResult, 1)}
	loader.updates <- []matchContextResult{{index: 0, text: "a line"}}
	close(loader.updates) // both seen in one poll
	app := testLayoutApp(1)
	app.search.matchLoader = loader
	app.pollMatchContextUpdates()
	if view.rows[0].text != "a line" || view.filtered.rows != nil || !app.pendingRedraw || app.search.matchLoader != nil {
		t.Fatalf("rows %+v, filtered %+v", view.rows, view.filtered)
	}
}
