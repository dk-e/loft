package drive

import (
	"context"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// Keys sitting on, or either side of, a range boundary must be listed exactly once.
func TestListRangesCoverEveryKeyOnce(t *testing.T) {
	want := []string{"!", "0", "8", "8a", "9", "G", "G0", "O", "W", "Z", "_private/", "_private/a.png", "_private/z.png",
		"_privateish", "a", "h", "h1", "p", "x", "x1", "zz", "é"}
	hidden := []string{"_private/.loft/settings.json", "_private/.loft/thumbs/abc"}
	stored := append(slices.Clone(want), hidden...)
	slices.Sort(stored)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		type content struct{ Key string }
		var page struct {
			XMLName               xml.Name `xml:"ListBucketResult"`
			Contents              []content
			IsTruncated           bool
			NextContinuationToken string
		}
		after := r.URL.Query().Get("start-after")
		if token := r.URL.Query().Get("continuation-token"); token != "" {
			after = token
		}
		for _, k := range stored {
			if k <= after {
				continue
			}
			if len(page.Contents) == 2 {
				page.IsTruncated, page.NextContinuationToken = true, page.Contents[1].Key
				break
			}
			page.Contents = append(page.Contents, content{k})
		}
		xml.NewEncoder(w).Encode(page)
	}))
	defer server.Close()

	r2, err := NewR2(server.URL, "bucket", "id", "secret")
	if err != nil {
		t.Fatal(err)
	}
	objects, err := r2.List(context.Background(), listRanges)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range objects {
		got = append(got, o.Key)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}
