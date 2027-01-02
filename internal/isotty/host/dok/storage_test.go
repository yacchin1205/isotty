package dok

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The URL that gets an object is signed as AWS's own example of a
// presigned URL is, so S3 and what speaks it take it.
// https://docs.aws.amazon.com/AmazonS3/latest/API/sigv4-query-string-auth.html
func TestGetURLIsSignedAsS3Wants(t *testing.T) {
	s := &Storage{
		Base: "https://s3.amazonaws.com", Region: "us-east-1", Bucket: "examplebucket",
		AccessKeyID: "AKIAIOSFODNN7EXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		Now: func() time.Time { return time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC) },
	}
	// The bucket is in the path, as Sakura's object storage was seen to
	// take it.
	got := s.GetURL("test.txt", 24*time.Hour)
	want := "https://s3.amazonaws.com/examplebucket/test.txt?X-Amz-Algorithm=AWS4-HMAC-SHA256" +
		"&X-Amz-Credential=AKIAIOSFODNN7EXAMPLE%2F20130524%2Fus-east-1%2Fs3%2Faws4_request&X-Amz-Date=20130524T000000Z" +
		"&X-Amz-Expires=86400&X-Amz-SignedHeaders=host&X-Amz-Signature="
	if !strings.HasPrefix(got, want) || len(got) != len(want)+64 {
		t.Fatalf("url = %s", got)
	}
	// AWS's example has the bucket in the host name: its canonical
	// request, signed here, gives the signature AWS publishes.
	scope, signature := s.sign("20130524T000000Z", strings.Join([]string{"GET", "/test.txt",
		"X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=AKIAIOSFODNN7EXAMPLE%2F20130524%2Fus-east-1%2Fs3%2Faws4_request&X-Amz-Date=20130524T000000Z&X-Amz-Expires=86400&X-Amz-SignedHeaders=host",
		"host:examplebucket.s3.amazonaws.com", "", "host", "UNSIGNED-PAYLOAD"}, "\n"))
	if scope != "20130524/us-east-1/s3/aws4_request" || signature != "aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404" {
		t.Fatalf("signature = %s, scope = %s", signature, scope)
	}
}

// A file is put and deleted with requests that carry the digest of their
// body and a signature over it; an answer other than the one S3 gives for
// success is an error that names what was asked.
func TestPutAndDeleteAreSigned(t *testing.T) {
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, r.Method+" "+r.URL.EscapedPath()+" "+r.Header.Get("x-amz-content-sha256")+" "+string(body))
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=key/20270102/jp-north-1/s3/aws4_request, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=") {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		switch {
		case strings.Contains(r.URL.Path, "refused"):
			http.Error(w, "<Error><Code>AccessDenied</Code></Error>", http.StatusForbidden)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer server.Close()
	s := &Storage{Base: server.URL, Region: "jp-north-1", Bucket: "b", AccessKeyID: "key", SecretAccessKey: "secret",
		HTTP: server.Client(), Now: func() time.Time { return time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC) }}
	if err := s.Put("isotty/p/in put.tgz", []byte("abc")); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("isotty/p/in put.tgz"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"PUT /b/isotty/p/in%20put.tgz ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad abc",
		"DELETE /b/isotty/p/in%20put.tgz e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855 ",
	}
	if strings.Join(seen, "\n") != strings.Join(want, "\n") {
		t.Fatalf("seen\n%s", strings.Join(seen, "\n"))
	}
	if err := s.Put("refused", nil); err == nil || !strings.Contains(err.Error(), "PUT refused: 403 Forbidden") || !strings.Contains(err.Error(), "AccessDenied") {
		t.Fatalf("a refused put: %v", err)
	}
}
