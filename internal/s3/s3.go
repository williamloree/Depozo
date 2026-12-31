// Package s3 talks to Cloudflare R2 and other S3 storages: put, get, list and delete.
package s3

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Bucket is where copies go. Prefix is empty or ends with "/".
type Bucket struct {
	Endpoint, Region, Name, Prefix, Key, Secret string
}

type Object struct {
	Key  string
	Size int64
}

// It never follows a redirect: the signature would go to another server.
var client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (b Bucket) Valid() bool {
	u, err := url.Parse(b.Endpoint)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil && strings.Trim(u.Path, "/") == "" && u.RawQuery == "" &&
		b.Region != "" && b.Name != "" && !strings.ContainsAny(b.Name, "/?# ") && b.Key != "" && b.Secret != ""
}

// Put sends one file. shortcut: a single request, S3 stops at 5 GB; send in parts beyond.
func (b Bucket) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	res, err := b.do(ctx, "PUT", key, nil, r, size)
	if err != nil {
		return err
	}
	return res.Close()
}

func (b Bucket) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	return b.do(ctx, "GET", key, nil, nil, 0)
}

func (b Bucket) Delete(ctx context.Context, key string) error {
	res, err := b.do(ctx, "DELETE", key, nil, nil, 0)
	if err != nil {
		return err
	}
	return res.Close()
}

// List returns keys without the bucket's prefix, in alphabetical order.
func (b Bucket) List(ctx context.Context, prefix string) ([]Object, error) {
	var out []Object
	for next := ""; ; {
		q := url.Values{"list-type": {"2"}, "prefix": {b.Prefix + prefix}}
		if next != "" {
			q.Set("continuation-token", next)
		}
		res, err := b.do(ctx, "GET", "", q, nil, 0)
		if err != nil {
			return nil, err
		}
		var page struct {
			Contents []Object
			Next     string `xml:"NextContinuationToken"`
		}
		err = xml.NewDecoder(io.LimitReader(res, 16<<20)).Decode(&page)
		res.Close()
		if err != nil {
			return nil, err
		}
		for _, o := range page.Contents {
			o.Key = strings.TrimPrefix(o.Key, b.Prefix)
			out = append(out, o)
		}
		if next = page.Next; next == "" {
			return out, nil
		}
	}
}

func (b Bucket) do(ctx context.Context, method, key string, q url.Values, body io.Reader, size int64) (io.ReadCloser, error) {
	where := "/" + b.Name
	if key != "" {
		where += "/" + escape(b.Prefix+key)
	}
	query := strings.ReplaceAll(q.Encode(), "+", "%20")
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(b.Endpoint, "/")+where+"?"+query, body)
	if err != nil {
		return nil, err
	}
	req.ContentLength = size
	if size == 0 {
		req.Body = nil
	}
	b.sign(req, where, query, time.Now().UTC())
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 {
		defer res.Body.Close()
		var e struct{ Code, Message string }
		text, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
		if xml.Unmarshal(text, &e) == nil && e.Code != "" {
			return nil, errors.New("storage: " + e.Code + ": " + e.Message)
		}
		return nil, errors.New("storage: " + res.Status)
	}
	return res.Body, nil
}

// sign follows AWS Signature Version 4. The content is protected by HTTPS, not by the signature.
func (b Bucket) sign(req *http.Request, where, query string, now time.Time) {
	stamp, day := now.Format("20060102T150405Z"), now.Format("20060102")
	const content = "UNSIGNED-PAYLOAD"
	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("X-Amz-Content-Sha256", content)
	const names = "host;x-amz-content-sha256;x-amz-date"
	canonical := strings.Join([]string{req.Method, where, query, "host:" + req.URL.Host + "\nx-amz-content-sha256:" + content + "\nx-amz-date:" + stamp + "\n", names, content}, "\n")
	scope := day + "/" + b.Region + "/s3/aws4_request"
	sum := sha256.Sum256([]byte(canonical))
	k := []byte("AWS4" + b.Secret)
	for _, part := range []string{day, b.Region, "s3", "aws4_request", "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hex.EncodeToString(sum[:])} {
		h := hmac.New(sha256.New, k)
		h.Write([]byte(part))
		k = h.Sum(nil)
	}
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%x", b.Key, scope, names, k))
}

// escape keeps only what the signature leaves alone.
func escape(p string) string {
	var out strings.Builder
	for _, c := range []byte(p) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_.~/", c) >= 0 {
			out.WriteByte(c)
		} else {
			fmt.Fprintf(&out, "%%%02X", c)
		}
	}
	return out.String()
}
