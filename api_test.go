package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCyclesResponseFormats(t *testing.T) {
	const items = `[{"CYCLE_ID":"N1","DATE_FROM":"01.12.2026","DATE_TO":"03.12.2026","COURSES":"42, 43"}]`
	for _, tc := range []struct {
		body    string
		count   int
		wantErr bool
	}{
		{items, 2, false},
		{`{"items":` + items + `}`, 2, false},
		{"[]", 0, false},
		{"\ufeff \n[ ]", 0, false},
		{`{"items":[]}`, 0, false},
		{`{"error":"access denied"}`, 0, true},
		{`[{"error":"access denied"}]`, 0, true},
		{"null", 0, true},
		{"[", 0, true},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, tc.body)
		}))
		a := newAPI(settings{AppsURL: server.URL, Login: "test", APIKey: "test"})
		cycles, err := a.cycles()
		server.Close()
		if (err != nil) != tc.wantErr {
			t.Fatalf("ответ %q, ошибка %v", tc.body, err)
		}
		if err != nil {
			continue
		}
		w := &inboxWindow{}
		if err := w.setCycles([]cycle{{ID: "N1", Numbers: []string{"42"}}}); err != nil {
			t.Fatal(err)
		}
		if err := w.setCycles(cycles); err != nil {
			t.Fatal(err)
		}
		if w.state.Count != tc.count || len(w.state.Rows) != tc.count || (tc.count == 0 && len(w.groups) > 0) {
			t.Fatalf("ответ %q, состояние %+v, группы %v", tc.body, w.state, w.groups)
		}
	}
}
