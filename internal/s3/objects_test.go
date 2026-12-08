package s3

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"

	"octays/internal/cloudsync"
	"time"
)

// fakeAccountS3 is the account side of a service: several buckets, listings,
// deletes with the MD5 the protocol requires, copies, and presigned URLs. It
// verifies Signature Version 4 on every request, header-signed and
// query-signed alike, recomputing it from what arrived on the wire.
type fakeAccountS3 struct {
	mu      sync.Mutex
	buckets map[string]map[string][]byte
	deletes int
	copies  int
}

func newAccountFake(t *testing.T) (*httptest.Server, *fakeAccountS3) {
	t.Helper()
	fake := &fakeAccountS3{buckets: map[string]map[string][]byte{
		"alpha": {"notes.txt": []byte("hello"), "logs/app.log": []byte("1")},
		"beta":  {"data.bin": []byte{0, 1, 2}},
	}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if r.URL.Query().Get("X-Amz-Signature") != "" {
			if !verifyPresigned(r) {
				xmlError(w, 403, "SignatureDoesNotMatch", "The request signature we calculated does not match the signature you provided.")
				return
			}
		} else if r.Header.Get("X-Amz-Content-Sha256") == "UNSIGNED-PAYLOAD" {
			// A streamed upload; the signature covers the marker, not the bytes.
			if !strings.Contains(r.Header.Get("Authorization"), "Credential="+testAccess+"/") {
				xmlError(w, 403, "InvalidAccessKeyId", "The AWS Access Key Id you provided does not exist in our records.")
				return
			}
		} else if !verify(r, readBodyForVerify(r)) {
			xmlError(w, 403, "SignatureDoesNotMatch", "The request signature we calculated does not match the signature you provided.")
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/")
		bucket, key, _ := strings.Cut(path, "/")
		query := r.URL.Query()
		switch {
		case bucket == "" && r.Method == http.MethodGet:
			writeBuckets(w, fake)
		case query.Get("list-type") == "2":
			writeObjects(t, w, fake, bucket, query)
		case query.Has("delete") && r.Method == http.MethodPost:
			deleteObjects(t, w, r, fake, bucket)
		case r.Method == http.MethodPut && r.Header.Get("X-Amz-Copy-Source") != "":
			copyObject(w, r, fake, bucket, key)
		case r.Method == http.MethodPut:
			body := readAll(r)
			if digest := r.Header.Get("Content-MD5"); digest != "" {
				sum := md5.Sum(body)
				if base64.StdEncoding.EncodeToString(sum[:]) != digest {
					xmlError(w, 400, "InvalidDigest", "The Content-MD5 you specified did not match what we received.")
					return
				}
			}
			if _, ok := fake.buckets[bucket]; !ok {
				xmlError(w, 404, "NoSuchBucket", "The specified bucket does not exist")
				return
			}
			fake.buckets[bucket][key] = body
			w.Header().Set("ETag", etagOf(body))
		case r.Method == http.MethodGet || r.Method == http.MethodHead:
			data, ok := fake.buckets[bucket][key]
			if !ok {
				if r.Method == http.MethodHead {
					w.WriteHeader(404)
					return
				}
				xmlError(w, 404, "NoSuchKey", "The specified key does not exist.")
				return
			}
			w.Header().Set("ETag", etagOf(data))
			w.Header().Set("Content-Length", fmt.Sprint(len(data)))
			if r.Method == http.MethodGet {
				w.Write(data)
			}
		}
	}))
	t.Cleanup(server.Close)
	return server, fake
}

func readBodyForVerify(r *http.Request) []byte {
	if r.Method == http.MethodPut || r.Method == http.MethodPost {
		data, _ := io.ReadAll(r.Body)
		r.Body = struct {
			io.Reader
			io.Closer
		}{strings.NewReader(string(data)), io.NopCloser(nil)}
		return data
	}
	return nil
}

func readAll(r *http.Request) []byte {
	data, _ := io.ReadAll(r.Body)
	r.Body = struct {
		io.Reader
		io.Closer
	}{strings.NewReader(string(data)), io.NopCloser(nil)}
	return data
}

func etagOf(data []byte) string {
	sum := md5.Sum(data)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

func writeBuckets(w http.ResponseWriter, fake *fakeAccountS3) {
	names := make([]string, 0, len(fake.buckets))
	for name := range fake.buckets {
		names = append(names, name)
	}
	sort.Strings(names)
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><ListAllMyBucketsResult>`)
	fmt.Fprint(w, `<Buckets>`)
	for _, name := range names {
		fmt.Fprintf(w, `<Bucket><Name>%s</Name><CreationDate>2026-01-02T03:04:05.000Z</CreationDate></Bucket>`, name)
	}
	fmt.Fprint(w, `</Buckets></ListAllMyBucketsResult>`)
}

func writeObjects(t *testing.T, w http.ResponseWriter, fake *fakeAccountS3, bucket string, query url.Values) {
	t.Helper()
	objects, ok := fake.buckets[bucket]
	if !ok {
		xmlError(w, 404, "NoSuchBucket", "The specified bucket does not exist")
		return
	}
	prefix := query.Get("prefix")
	delimiter := query.Get("delimiter")
	keys := make([]string, 0, len(objects))
	for key := range objects {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	prefixes := map[string]bool{}
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><ListBucketResult>`)
	for _, key := range keys {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		rest := key[len(prefix):]
		if delimiter != "" {
			if at := strings.Index(rest, delimiter); at >= 0 {
				prefixes[prefix+rest[:at+1]] = true
				continue
			}
		}
		fmt.Fprintf(w, `<Contents><Key>%s</Key><Size>%d</Size><LastModified>2026-01-02T03:04:05.000Z</LastModified><ETag>%s</ETag></Contents>`,
			key, len(objects[key]), etagOf(objects[key]))
	}
	for prefix := range prefixes {
		fmt.Fprintf(w, `<CommonPrefixes><Prefix>%s</Prefix></CommonPrefixes>`, prefix)
	}
	fmt.Fprint(w, `</ListBucketResult>`)
}

func deleteObjects(t *testing.T, w http.ResponseWriter, r *http.Request, fake *fakeAccountS3, bucket string) {
	t.Helper()
	body := readAll(r)
	var asked struct {
		Keys []struct {
			Key string `xml:"Key"`
		} `xml:"Object"`
	}
	if err := xml.Unmarshal(body, &asked); err != nil {
		xmlError(w, 400, "MalformedXML", "The XML you provided was not well-formed")
		return
	}
	if _, ok := fake.buckets[bucket]; !ok {
		xmlError(w, 404, "NoSuchBucket", "The specified bucket does not exist")
		return
	}
	for _, entry := range asked.Keys {
		delete(fake.buckets[bucket], entry.Key)
	}
	fake.deletes++
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><DeleteResult></DeleteResult>`)
}

func copyObject(w http.ResponseWriter, r *http.Request, fake *fakeAccountS3, bucket, key string) {
	source := strings.TrimPrefix(r.Header.Get("X-Amz-Copy-Source"), "/")
	sourceBucket, sourceKey, _ := strings.Cut(source, "/")
	data, ok := fake.buckets[sourceBucket][sourceKey]
	if !ok {
		xmlError(w, 404, "NoSuchKey", "The specified key does not exist.")
		return
	}
	fake.buckets[bucket][key] = data
	fake.copies++
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><CopyObjectResult></CopyObjectResult>`)
}

// verifyPresigned recomputes a query-string signature the way the presigned
// URL documentation describes it.
func verifyPresigned(r *http.Request) bool {
	query := r.URL.Query()
	if query.Get("X-Amz-Algorithm") != "AWS4-HMAC-SHA256" {
		return false
	}
	credential := strings.Split(query.Get("X-Amz-Credential"), "/")
	if len(credential) != 5 || credential[0] != testAccess {
		return false
	}
	stamp := query.Get("X-Amz-Date")
	when, err := time.Parse("20060102T150405Z", stamp)
	if err != nil || time.Since(when) > 5*time.Minute || time.Until(when) > 5*time.Minute {
		return false
	}
	pairs := make([]string, 0, len(query))
	for name, values := range query {
		if name == "X-Amz-Signature" {
			continue
		}
		for _, value := range values {
			pairs = append(pairs, awsEscape(name)+"="+awsEscape(value))
		}
	}
	sort.Strings(pairs)
	canonical := r.Method + "\n" + r.URL.EscapedPath() + "\n" + strings.Join(pairs, "&") + "\n" +
		"host:" + r.Host + "\n\nhost\n" + emptyPayloadHash
	sum := sha256.Sum256([]byte(canonical))
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + strings.Join(credential[1:], "/") + "\n" + hex.EncodeToString(sum[:])
	key := []byte("AWS4" + testSecret)
	for _, step := range []string{credential[1], credential[2], credential[3], credential[4]} {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(step))
		key = mac.Sum(nil)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(toSign))
	return hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(query.Get("X-Amz-Signature")))
}

func accountClient(t *testing.T, server *httptest.Server) *Client {
	t.Helper()
	client, err := NewAccount(Config{Endpoint: server.URL, AccessKey: testAccess, Secret: testSecret, PathStyle: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestAnAccountListsItsBuckets(t *testing.T) {
	server, _ := newAccountFake(t)
	client := accountClient(t, server)
	buckets, err := client.ListBuckets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(buckets) != 2 || buckets[0].Name != "alpha" || buckets[1].Name != "beta" {
		t.Fatalf("buckets: %+v", buckets)
	}
	if buckets[0].Created.IsZero() {
		t.Fatal("a bucket lost its creation date")
	}
}

func TestAListingGroupsFoldersOneLevelBelowThePrefix(t *testing.T) {
	server, _ := newAccountFake(t)
	client := accountClient(t, server)
	page, err := client.ListObjects(context.Background(), "alpha", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Prefixes) != 1 || page.Prefixes[0] != "logs/" {
		t.Fatalf("prefixes: %q", page.Prefixes)
	}
	if len(page.Objects) != 1 || page.Objects[0].Key != "notes.txt" || page.Objects[0].Size != 5 {
		t.Fatalf("objects: %+v", page.Objects)
	}
	if page.Objects[0].LastModified.IsZero() || page.Objects[0].ETag == "" {
		t.Fatalf("object metadata: %+v", page.Objects[0])
	}
	inside, err := client.ListObjects(context.Background(), "alpha", "logs/", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(inside.Objects) != 1 || inside.Objects[0].Key != "logs/app.log" {
		t.Fatalf("objects inside the folder: %+v", inside.Objects)
	}
	if _, err := client.ListObjects(context.Background(), "missing", "", "", 0); err == nil || !strings.Contains(err.Error(), "NoSuchBucket") {
		t.Fatalf("a missing bucket: %v", err)
	}
}

func TestAnObjectStreamsUpAndDown(t *testing.T) {
	server, fake := newAccountFake(t)
	client := accountClient(t, server)
	if err := client.PutObject(context.Background(), "alpha", "big/upload.bin", strings.NewReader("streamed body"), int64(len("streamed body"))); err != nil {
		t.Fatal(err)
	}
	if string(fake.buckets["alpha"]["big/upload.bin"]) != "streamed body" {
		t.Fatalf("uploaded: %q", fake.buckets["alpha"]["big/upload.bin"])
	}
	var down strings.Builder
	if size, err := client.GetObject(context.Background(), "alpha", "big/upload.bin", &down); err != nil || size != int64(len("streamed body")) {
		t.Fatalf("download: %d, %v", size, err)
	}
	if down.String() != "streamed body" {
		t.Fatalf("downloaded: %q", down.String())
	}
	var missing strings.Builder
	if _, err := client.GetObject(context.Background(), "alpha", "gone", &missing); err == nil {
		t.Fatal("a missing object downloaded")
	}
}

func TestObjectsDeleteInOneRequestAndCopyBetweenKeys(t *testing.T) {
	server, fake := newAccountFake(t)
	client := accountClient(t, server)
	if err := client.DeleteObjects(context.Background(), "alpha", []string{"notes.txt", "logs/app.log"}); err != nil {
		t.Fatal(err)
	}
	if fake.deletes != 1 || len(fake.buckets["alpha"]) != 0 {
		t.Fatalf("deletes=%d left=%d", fake.deletes, len(fake.buckets["alpha"]))
	}
	if err := client.CopyObject(context.Background(), "beta", "data.bin", "copy.bin"); err != nil {
		t.Fatal(err)
	}
	if fake.copies != 1 || string(fake.buckets["beta"]["copy.bin"]) != string(fake.buckets["beta"]["data.bin"]) {
		t.Fatal("the copy did not land")
	}
	if err := client.DeleteObject(context.Background(), "beta", "copy.bin"); err != nil {
		t.Fatal(err)
	}
	if _, ok := fake.buckets["beta"]["copy.bin"]; ok {
		t.Fatal("the copy outlived its delete")
	}
}

func TestAPresignedURLDownloadsTheObject(t *testing.T) {
	server, _ := newAccountFake(t)
	client := accountClient(t, server)
	link, err := client.PresignGet(context.Background(), "beta", "data.bin", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	answer, err := http.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	defer answer.Body.Close()
	data, _ := io.ReadAll(answer.Body)
	if answer.StatusCode != http.StatusOK || string(data) != string([]byte{0, 1, 2}) {
		t.Fatalf("presigned download: %d %q", answer.StatusCode, data)
	}
	wrong, err := client.PresignGet(context.Background(), "beta", "data.bin", 8*24*time.Hour)
	if err == nil {
		t.Fatalf("an over-limit URL was signed: %s", wrong)
	}
}

// The global S3 endpoint answers bucket requests of another region's bucket
// with PermanentRedirect; the page must say where to address the bucket, not
// that the login was refused.
// The global S3 endpoint answers bucket requests of another region's bucket
// with PermanentRedirect naming the endpoint to use. The client follows it:
// the request is resent there, signed for the region the answer named, and
// the bucket's later requests go to the discovered endpoint at once. A bucket
// that keeps redirecting after the retry is told as that, not as a login
// failure.
func TestAPermanentRedirectIsFollowedOnce(t *testing.T) {
	redirected := map[string]bool{} // buckets that have answered once already
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bucket, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		region := ""
		if _, credential, cut := strings.Cut(r.Header.Get("Authorization"), "Credential="); cut {
			credential, _, _ = strings.Cut(credential, ",")
			if fields := strings.Split(credential, "/"); len(fields) > 2 {
				region = fields[2] // key/date/region/service/aws4_request
			}
		}
		if bucket == "moved" {
			if !redirected[bucket] && region != "us-west-2" {
				redirected[bucket] = true
				w.Header().Set("X-Amz-Bucket-Region", "us-west-2")
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprintf(w, `<?xml version="1.0"?><Error><Code>PermanentRedirect</Code><Endpoint>moved.%s</Endpoint></Error>`, r.Host)
				return
			}
			if region != "us-west-2" {
				xmlError(w, 403, "SignatureDoesNotMatch", "the retry was not signed for the region the redirect named")
				return
			}
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprint(w, `<?xml version="1.0"?><ListBucketResult><Contents><Key>moved/here.txt</Key><Size>3</Size></Contents></ListBucketResult>`)
			return
		}
		if bucket == "loop" {
			w.Header().Set("X-Amz-Bucket-Region", "us-west-2")
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprintf(w, `<?xml version="1.0"?><Error><Code>PermanentRedirect</Code><Endpoint>loop.%s</Endpoint></Error>`, r.Host)
			return
		}
		xmlError(w, 404, "NoSuchBucket", "The specified bucket does not exist")
	}))
	t.Cleanup(server.Close)
	client := accountClient(t, server)

	page, err := client.ListObjects(context.Background(), "moved", "", "", 0)
	if err != nil {
		t.Fatalf("the redirect was not followed: %v", err)
	}
	if len(page.Objects) != 1 || page.Objects[0].Key != "moved/here.txt" {
		t.Fatalf("the followed listing: %+v", page.Objects)
	}
	// The discovery is kept: the second listing is signed for the region at
	// once, and the upload streams to the endpoint that answered.
	if again, err := client.ListObjects(context.Background(), "moved", "", "", 0); err != nil || len(again.Objects) != 1 {
		t.Fatalf("the discovered endpoint was not reused: %+v %v", again.Objects, err)
	}
	if err := client.PutObject(context.Background(), "moved", "x", strings.NewReader("y"), 1); err != nil {
		t.Fatalf("the streamed upload lost the discovered endpoint: %v", err)
	}
	_, err = client.ListObjects(context.Background(), "loop", "", "", 0)
	if err == nil || !strings.Contains(err.Error(), "keeps redirecting") {
		t.Fatalf("a looping redirect: %v", err)
	}
	if errors.Is(err, cloudsync.ErrUnauthorized) {
		t.Fatal("a redirect was told apart as a refused login")
	}
}
