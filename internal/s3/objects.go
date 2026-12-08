// Object management on the S3 client: listing buckets and objects, streaming
// uploads and downloads, deleting, copying and presigned URLs. The backup
// client in s3.go keeps its one fixed object; these methods address any object
// of the account, which is what the object-storage page browses.
package s3

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"octays/internal/cloudsync"
)

// Bucket is one bucket of the account.
type Bucket struct {
	Name    string
	Created time.Time
}

// Object is one object of a bucket, as a listing or a HEAD describes it.
type Object struct {
	Key          string
	Size         int64
	LastModified time.Time
	ETag         string
	StorageClass string
}

// ObjectPage is one page of a bucket listing: the objects under the prefix,
// the folder-like prefixes one delimiter level below it, and how to ask for
// the page after this one when Truncated.
type ObjectPage struct {
	Objects       []Object
	Prefixes      []string
	Continuation  string
	Truncated     bool
	CommonRemoved bool
}

// maxDeleteKeys is what one ?delete request may carry.
const maxDeleteKeys = 1000

// emptyPayloadHash is the SHA-256 of no body, the value every request without
// one signs.
const emptyPayloadHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// dedupSorted drops the repeats of a sorted list.
func dedupSorted(values []string) []string {
	out := values[:0]
	for index, value := range values {
		if index == 0 || value != values[index-1] {
			out = append(out, value)
		}
	}
	return out
}

// NewAccount checks the configuration the way New does, without naming an
// object: the storage page connects to the account first and picks its bucket
// after. Bucket and Key in the configuration are ignored.
func NewAccount(config Config, client *http.Client) (*Client, error) {
	config.Bucket, config.Key = "", ""
	base, err := url.Parse(strings.TrimSpace(config.Endpoint))
	if err != nil || base.Host == "" || base.User != nil {
		return nil, fmt.Errorf("s3: %q is not a server address", config.Endpoint)
	}
	if err := cloudsync.CheckAddress(base, config.AllowInsecureHTTP); err != nil {
		if errors.Is(err, cloudsync.ErrInsecure) {
			return nil, err
		}
		return nil, fmt.Errorf("s3: %q is not an http or https address", config.Endpoint)
	}
	if strings.TrimSpace(config.Region) == "" {
		config.Region = "us-east-1"
	}
	config.Region = strings.TrimSpace(config.Region)
	if config.AccessKey == "" || config.Secret == "" {
		return nil, errors.New("s3: an access key and its secret are required")
	}
	return &Client{config: config, base: base, http: cloudsync.HTTPClient(client, config.AllowInsecureHTTP)}, nil
}

// objectAddress is the URL of one object of one bucket, with query. An empty
// bucket is the service itself. The path is encoded the way it is signed, so
// the request line and the signature agree.
func (client *Client) objectAddress(bucket, key string, query url.Values) *url.URL {
	target := *client.base
	var segments []string
	if prefix := strings.Trim(client.base.Path, "/"); prefix != "" {
		segments = append(segments, strings.Split(prefix, "/")...)
	}
	if bucket != "" {
		if client.config.PathStyle {
			segments = append(segments, bucket)
		} else {
			target.Host = bucket + "." + client.base.Host
		}
		if key != "" {
			segments = append(segments, strings.Split(key, "/")...)
		}
	}
	escaped := make([]string, len(segments))
	for i, segment := range segments {
		escaped[i] = awsEscape(segment)
	}
	target.Path = "/" + strings.Join(segments, "/")
	target.RawPath = "/" + strings.Join(escaped, "/")
	target.RawQuery, target.Fragment = "", ""
	if len(query) > 0 {
		target.RawQuery = query.Encode()
	}
	return &target
}

// requestObject signs and sends one request to an object of a bucket. body is
// read fully when it is not nil, so its hash can be signed; use streamObject
// for a body too large to hold. An empty bucket addresses the service itself.
//
// A PermanentRedirect answer — the global s3.amazonaws.com gives bucket
// requests of another region's bucket one, naming the endpoint the bucket
// lives at — is followed: the request is resent once against that endpoint,
// signed for its region, and the discovery is kept so the bucket's later
// requests go there at once. A redirect that follows the retry is told as
// what it is: the service keeps moving the bucket.
func (client *Client) requestObject(ctx context.Context, method, bucket, key string, query url.Values, body []byte, header map[string]string) (*http.Response, error) {
	client = client.bucketClient(bucket)
	payloadHash := emptyPayloadHash
	if body != nil {
		sum := sha256.Sum256(body)
		payloadHash = hex.EncodeToString(sum[:])
	}
	response, err := client.sendObject(ctx, method, bucket, key, query, body, header, payloadHash)
	if err != nil {
		return nil, err
	}
	if endpoint, region := redirectTarget(response); endpoint != "" || region != "" {
		response.Body.Close()
		adapted, err := client.redirected(bucket, endpoint, region)
		if err != nil {
			return nil, err
		}
		response, err = adapted.sendObject(ctx, method, bucket, key, query, body, header, payloadHash)
		if err != nil {
			return nil, err
		}
		if endpoint, region := redirectTarget(response); endpoint != "" || region != "" {
			response.Body.Close()
			return nil, fmt.Errorf("s3: the bucket keeps redirecting (%s): set the account's endpoint and region to it", endpoint)
		}
	}
	return response, nil
}

// redirectTarget reads where a PermanentRedirect says the bucket lives: the
// endpoint in the XML and the region in a header. The body is left readable
// whether or not it was the redirect.
func redirectTarget(response *http.Response) (endpoint, region string) {
	if response.StatusCode != http.StatusForbidden {
		return "", ""
	}
	data, _ := io.ReadAll(io.LimitReader(response.Body, 8<<10))
	response.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(data), response.Body), response.Body}
	var redirected struct {
		Code     string `xml:"Code"`
		Endpoint string `xml:"Endpoint"`
	}
	if xml.Unmarshal(data, &redirected) != nil || redirected.Code != "PermanentRedirect" {
		return "", ""
	}
	return redirected.Endpoint, response.Header.Get("X-Amz-Bucket-Region")
}

// bucketEndpoints remembers where each redirected bucket lives, shared by the
// adapted copies of one client.
type bucketEndpoints struct {
	mu     sync.Mutex
	host   map[string]*url.URL // bucket -> the service endpoint it answered
	region map[string]string   // bucket -> the region it answered
}

// bucketClient is this client, or the adapted copy that carries a bucket's
// discovered endpoint. It is nil-safe: an account client without the cache
// (older callers) answers itself.
func (client *Client) bucketClient(bucket string) *Client {
	if client.endpoints == nil || bucket == "" {
		return client
	}
	client.endpoints.mu.Lock()
	base, host := client.endpoints.host[bucket], client.endpoints.region[bucket]
	client.endpoints.mu.Unlock()
	if base == nil {
		return client
	}
	return client.copyAt(base, host)
}

// redirected adapts the client to where the bucket's PermanentRedirect said it
// lives, and remembers it. The endpoint the service names is the bucket's own
// virtual host; its "bucket." prefix comes off, and the addressing style the
// account chose stays, so the adapted endpoint is the service's regional
// address either way.
func (client *Client) redirected(bucket, endpoint, region string) (*Client, error) {
	if bucket == "" || endpoint == "" && region == "" {
		return nil, fmt.Errorf("s3: the bucket lives at another endpoint: set the account's endpoint to it")
	}
	if endpoint == "" {
		return nil, fmt.Errorf("s3: the bucket lives in region %s: set the account's endpoint and region to it", region)
	}
	// The answer names a bare host, such as bucket.s3.cn-north-1.amazonaws.com.cn.
	target, err := url.Parse(endpoint)
	if err != nil || target.Host == "" {
		if strings.Contains(endpoint, "://") {
			return nil, fmt.Errorf("s3: the redirect named %q, which is not an address", endpoint)
		}
		if target, err = url.Parse("https://" + endpoint); err != nil || target.Host == "" {
			return nil, fmt.Errorf("s3: the redirect named %q, which is not an address", endpoint)
		}
	}
	target.Scheme = client.base.Scheme
	if host, found := strings.CutPrefix(target.Host, bucket+"."); found {
		target.Host = host
	}
	if client.endpoints == nil {
		client.endpoints = &bucketEndpoints{host: map[string]*url.URL{}, region: map[string]string{}}
	}
	client.endpoints.mu.Lock()
	client.endpoints.host[bucket] = target
	if region != "" {
		client.endpoints.region[bucket] = region
	} else {
		region = client.endpoints.region[bucket]
	}
	client.endpoints.mu.Unlock()
	return client.copyAt(target, region), nil
}

// copyAt is this client answering at base, signed for region when it names
// one. The adapted copy shares the discovery cache, so every bucket keeps its
// own endpoint on one account client.
func (client *Client) copyAt(base *url.URL, region string) *Client {
	adapted := *client
	adapted.base = base
	if region != "" {
		adapted.config = client.config
		adapted.config.Region = region
	}
	adapted.adapted = true
	return &adapted
}

// sendObject signs and sends an already-hashed request, the body held whole.
// It is the send half of requestObject, factored out so the redirect retry can
// resend against an adapted client.
func (client *Client) sendObject(ctx context.Context, method, bucket, key string, query url.Values, body []byte, header map[string]string, payloadHash string) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, client.objectAddress(bucket, key, query).String(), reader)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "octays")
	for name, value := range header {
		request.Header.Set(name, value)
	}
	request.Header.Set("X-Amz-Content-Sha256", payloadHash)
	now := time.Now
	if client.Now != nil {
		now = client.Now
	}
	signV4(request, payloadHash, client.config.AccessKey, client.config.Secret, client.config.Region, "s3", now())
	return client.http.Do(request)
}

// streamObject sends one request whose body is read from a file, signing
// UNSIGNED-PAYLOAD: every S3-compatible service accepts it, and hashing a
// multi-gigabyte upload before it starts would hold it all in memory. A
// PermanentRedirect is followed the way requestObject follows one.
func (client *Client) streamObject(ctx context.Context, method, bucket, key string, query url.Values, contentLength int64, read io.Reader, header map[string]string) (*http.Response, error) {
	client = client.bucketClient(bucket)
	send := func(to *Client) (*http.Response, error) {
		request, err := http.NewRequestWithContext(ctx, method, to.objectAddress(bucket, key, query).String(), read)
		if err != nil {
			return nil, err
		}
		request.Header.Set("User-Agent", "octays")
		for name, value := range header {
			request.Header.Set(name, value)
		}
		if contentLength >= 0 {
			request.ContentLength = contentLength
		}
		const unsigned = "UNSIGNED-PAYLOAD"
		request.Header.Set("X-Amz-Content-Sha256", unsigned)
		now := time.Now
		if to.Now != nil {
			now = to.Now
		}
		signV4(request, unsigned, to.config.AccessKey, to.config.Secret, to.config.Region, "s3", now())
		return to.http.Do(request)
	}
	response, err := send(client)
	if err != nil {
		return nil, err
	}
	if endpoint, region := redirectTarget(response); endpoint != "" || region != "" {
		response.Body.Close()
		adapted, err := client.redirected(bucket, endpoint, region)
		if err != nil {
			return nil, err
		}
		response, err = send(adapted)
		if err != nil {
			return nil, err
		}
		if endpoint, region := redirectTarget(response); endpoint != "" || region != "" {
			response.Body.Close()
			return nil, fmt.Errorf("s3: the bucket keeps redirecting (%s): set the account's endpoint and region to it", endpoint)
		}
	}
	return response, nil
}

// ListBuckets lists the buckets the account may see, by name.
func (client *Client) ListBuckets(ctx context.Context) ([]Bucket, error) {
	response, err := client.requestObject(ctx, http.MethodGet, "", "", nil, nil, nil)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if _, err := check(response); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var listed struct {
		Buckets struct {
			Bucket []struct {
				Name         string `xml:"Name"`
				CreationDate string `xml:"CreationDate"`
			} `xml:"Bucket"`
		} `xml:"Buckets"`
	}
	if err := xml.Unmarshal(data, &listed); err != nil {
		return nil, fmt.Errorf("s3: the bucket list is malformed: %w", err)
	}
	buckets := make([]Bucket, 0, len(listed.Buckets.Bucket))
	for _, entry := range listed.Buckets.Bucket {
		bucket := Bucket{Name: entry.Name}
		bucket.Created, _ = time.Parse(time.RFC3339, entry.CreationDate)
		buckets = append(buckets, bucket)
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i].Name < buckets[j].Name })
	return buckets, nil
}

// ListObjects lists one page of a bucket below prefix, grouping the level
// under it as prefixes (delimiter "/"). after continues a listing the service
// truncated; limit caps a page, 0 keeps the service's default. Objects whose
// key ends in "/" — folders made as objects — are dropped from Objects and
// named in Prefixes, so the two list only what the browser shows.
func (client *Client) ListObjects(ctx context.Context, bucket, prefix, after string, limit int) (ObjectPage, error) {
	query := url.Values{}
	query.Set("list-type", "2")
	if prefix != "" {
		query.Set("prefix", prefix)
	}
	if after != "" {
		query.Set("start-after", after)
	}
	if limit > 0 {
		query.Set("max-keys", strconv.Itoa(limit))
	}
	if prefix == "" || strings.HasSuffix(prefix, "/") {
		query.Set("delimiter", "/")
	}
	response, err := client.requestObject(ctx, http.MethodGet, bucket, "", query, nil, nil)
	if err != nil {
		return ObjectPage{}, err
	}
	defer response.Body.Close()
	if _, err := check(response); err != nil {
		return ObjectPage{}, err
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return ObjectPage{}, err
	}
	var listed struct {
		IsTruncated      bool   `xml:"IsTruncated"`
		NextContinuation string `xml:"NextContinuationToken"`
		Contents         []struct {
			Key          string `xml:"Key"`
			Size         string `xml:"Size"`
			LastModified string `xml:"LastModified"`
			ETag         string `xml:"ETag"`
			StorageClass string `xml:"StorageClass"`
		} `xml:"Contents"`
		CommonPrefixes []struct {
			Prefix string `xml:"Prefix"`
		} `xml:"CommonPrefixes"`
	}
	if err := xml.Unmarshal(data, &listed); err != nil {
		return ObjectPage{}, fmt.Errorf("s3: the object list is malformed: %w", err)
	}
	page := ObjectPage{Truncated: listed.IsTruncated, Continuation: listed.NextContinuation}
	for _, entry := range listed.Contents {
		if strings.HasSuffix(entry.Key, "/") {
			// A folder object shows as the folder its key names.
			folder := strings.TrimSuffix(entry.Key, "/")
			if folder != strings.TrimSuffix(prefix, "/") {
				page.Prefixes = append(page.Prefixes, folder+"/")
			}
			page.CommonRemoved = true
			continue
		}
		object := Object{Key: entry.Key, ETag: strings.Trim(entry.ETag, `"`), StorageClass: entry.StorageClass}
		object.Size, _ = strconv.ParseInt(entry.Size, 10, 64)
		object.LastModified, _ = time.Parse(time.RFC3339, entry.LastModified)
		page.Objects = append(page.Objects, object)
	}
	for _, entry := range listed.CommonPrefixes {
		if entry.Prefix != strings.TrimSuffix(prefix, "/")+"/" || entry.Prefix == "" {
			page.Prefixes = append(page.Prefixes, entry.Prefix)
		}
	}
	sort.Strings(page.Prefixes)
	page.Prefixes = dedupSorted(page.Prefixes)
	sort.Slice(page.Objects, func(i, j int) bool { return page.Objects[i].Key < page.Objects[j].Key })
	return page, nil
}

// HeadObject reads one object's metadata. A missing object is ErrNotFound.
func (client *Client) HeadObject(ctx context.Context, bucket, key string) (Object, error) {
	response, err := client.requestObject(ctx, http.MethodHead, bucket, key, nil, nil, nil)
	if err != nil {
		return Object{}, err
	}
	defer response.Body.Close()
	code, err := check(response)
	if response.StatusCode == http.StatusNotFound && (code == "NoSuchKey" || code == "") {
		return Object{}, cloudsync.ErrNotFound
	}
	if err != nil {
		return Object{}, err
	}
	if response.StatusCode != http.StatusOK {
		return Object{}, fmt.Errorf("s3: the server answered %s", response.Status)
	}
	object := Object{Key: key, ETag: strings.Trim(response.Header.Get("ETag"), `"`), StorageClass: response.Header.Get("X-Amz-Storage-Class")}
	object.Size, _ = strconv.ParseInt(response.Header.Get("Content-Length"), 10, 64)
	object.LastModified, _ = http.ParseTime(response.Header.Get("Last-Modified"))
	return object, nil
}

// GetObject streams one object to write, reporting what was copied. A missing
// object is ErrNotFound.
func (client *Client) GetObject(ctx context.Context, bucket, key string, write io.Writer) (int64, error) {
	response, err := client.requestObject(ctx, http.MethodGet, bucket, key, nil, nil, nil)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	code, err := check(response)
	if response.StatusCode == http.StatusNotFound && (code == "NoSuchKey" || code == "") {
		return 0, cloudsync.ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if response.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("s3: the server answered %s", response.Status)
	}
	return io.Copy(write, response.Body)
}

// PutObject uploads one object, reading size bytes from read. A negative size
// sends chunked, which every service accepts for an unknown length.
func (client *Client) PutObject(ctx context.Context, bucket, key string, read io.Reader, size int64) error {
	query := url.Values{}
	if key == "" {
		return errors.New("s3: an object key is required")
	}
	response, err := client.streamObject(ctx, http.MethodPut, bucket, key, query, size, read,
		map[string]string{"Content-Type": "application/octet-stream"})
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if _, err := check(response); err != nil {
		return err
	}
	return nil
}

// DeleteObject removes one object. A missing object is not an error, the way
// S3 itself answers a delete of what is already gone.
func (client *Client) DeleteObject(ctx context.Context, bucket, key string) error {
	return client.DeleteObjects(ctx, bucket, []string{key})
}

// DeleteObjects removes up to a thousand objects of one bucket in one request.
// The keys are url-encoded as the service requires; a service that answers an
// error for one key fails the whole call, with the service's own words.
func (client *Client) DeleteObjects(ctx context.Context, bucket string, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	if len(keys) > maxDeleteKeys {
		return fmt.Errorf("s3: %d keys at once is over the %d one delete carries", len(keys), maxDeleteKeys)
	}
	var body struct {
		XMLName struct{} `xml:"Delete"`
		Quiet   bool     `xml:"Quiet"`
		Keys    []struct {
			Key string `xml:"Key"`
		} `xml:"Object"`
	}
	body.Quiet = true
	for _, key := range keys {
		body.Keys = append(body.Keys, struct {
			Key string `xml:"Key"`
		}{Key: key})
	}
	encoded, err := xml.Marshal(body)
	if err != nil {
		return err
	}
	encoded = append([]byte(xml.Header), encoded...)
	// S3 requires the body's MD5 on a delete; the header is signed with the rest.
	digest := md5.Sum(encoded)
	query := url.Values{}
	query.Set("delete", "")
	response, err := client.requestObject(ctx, http.MethodPost, bucket, "", query, encoded,
		map[string]string{"Content-Type": "application/xml", "Content-MD5": base64.StdEncoding.EncodeToString(digest[:])})
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if _, err := check(response); err != nil {
		return err
	}
	return nil
}

// CopyObject copies one object of one bucket to another key of the same
// bucket. It is also how a rename or a move inside the bucket is done.
func (client *Client) CopyObject(ctx context.Context, bucket, from, to string) error {
	source := path.Join("/", bucket, from)
	response, err := client.requestObject(ctx, http.MethodPut, bucket, to, nil, nil,
		map[string]string{"X-Amz-Copy-Source": source, "Content-Type": "application/octet-stream"})
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if _, err := check(response); err != nil {
		return err
	}
	return nil
}

// PresignGet returns a URL that downloads one object without credentials until
// it expires. The URL carries the signature in its query, so it works in a
// browser and a curl, and it is only as secret as wherever it is shared.
func (client *Client) PresignGet(ctx context.Context, bucket, key string, expires time.Duration) (string, error) {
	if expires < 1*time.Second || expires > 7*24*time.Hour {
		return "", fmt.Errorf("s3: a presigned URL lives 1s to 7d, not %s", expires)
	}
	now := time.Now
	if client.Now != nil {
		now = client.Now
	}
	at := now().UTC()
	query := url.Values{}
	query.Set("X-Amz-Algorithm", algorithm)
	query.Set("X-Amz-Credential", strings.Join([]string{
		client.config.AccessKey, at.Format("20060102"), client.config.Region, "s3", "aws4_request"}, "/"))
	query.Set("X-Amz-Date", at.Format(dateLayout))
	query.Set("X-Amz-Expires", strconv.FormatInt(int64(expires/time.Second), 10))
	query.Set("X-Amz-SignedHeaders", "host")
	canonical := presignQuery(query)
	target := client.objectAddress(bucket, key, nil)
	canonicalRequest := strings.Join([]string{
		http.MethodGet,
		target.EscapedPath(),
		canonical,
		"host:" + target.Host + "\n",
		"host",
		emptyPayloadHash,
	}, "\n")
	scope := at.Format("20060102") + "/" + client.config.Region + "/s3/aws4_request"
	digest := sha256.Sum256([]byte(canonicalRequest))
	toSign := algorithm + "\n" + at.Format(dateLayout) + "\n" + scope + "\n" + hex.EncodeToString(digest[:])
	mac := hmacSHA256([]byte("AWS4"+client.config.Secret), at.Format("20060102"))
	mac = hmacSHA256(mac, client.config.Region)
	mac = hmacSHA256(mac, "s3")
	mac = hmacSHA256(mac, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(mac, toSign))
	target.RawQuery = canonical + "&X-Amz-Signature=" + signature
	return target.String(), nil
}

// presignQuery sorts and encodes the query the way the canonical request
// spells it, without the signature the caller adds after.
func presignQuery(query url.Values) string {
	pairs := make([]string, 0, len(query))
	for name, values := range query {
		for _, value := range values {
			pairs = append(pairs, awsEscape(name)+"="+awsEscape(value))
		}
	}
	sort.Strings(pairs)
	return strings.Join(pairs, "&")
}
