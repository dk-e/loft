package drive

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// Example from AWS's "Authenticating Requests: Using Query Parameters" documentation.
func TestPresignMatchesAWSExample(t *testing.T) {
	now := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	got := presignURL("https", "examplebucket.s3.amazonaws.com", "/test.txt", "GET", "us-east-1",
		"AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", 24*time.Hour, nil, now)
	want := "X-Amz-Signature=aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404"
	if !strings.HasSuffix(got, want) {
		t.Fatalf("signature mismatch:\n got %s\nwant suffix %s", got, want)
	}
}

// Example from AWS's "Signature Calculations for the Authorization Header" documentation (GET object).
func TestSignRequestMatchesAWSExample(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	req.Header.Set("Range", "bytes=0-9")
	signRequest(req, emptySHA256, "us-east-1", "AKIAIOSFODNN7EXAMPLE",
		"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))
	want := "Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got := req.Header.Get("Authorization"); !strings.HasSuffix(got, want) {
		t.Fatalf("signature mismatch:\n got %s\nwant suffix %s", got, want)
	}
}

func TestPathEncodesEachSegment(t *testing.T) {
	c := &R2{bucket: "files"}
	if got, want := c.path("My Folder/a+b (1).png"), "/files/My%20Folder/a%2Bb%20%281%29.png"; got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}
