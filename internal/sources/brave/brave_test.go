package brave

import "testing"

func TestParse(t *testing.T) {
	body := []byte(`{"type":"news","results":[
		{"title":"<strong>Demonstratie</strong> in Utrecht","url":"https://example.nl/a","description":"Boeren &amp; burgers","page_age":"2026-10-30T09:15:00"},
		{"title":"zonder url","url":""}]}`)
	items, err := Parse("brave", body)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items", len(items))
	}
	it := items[0]
	if it.Title != "Demonstratie in Utrecht" || it.Summary != "Boeren & burgers" || it.Published.Hour() != 9 {
		t.Errorf("item %+v", it)
	}
}
