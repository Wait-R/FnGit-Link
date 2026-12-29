package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"

	"fngitlink/internal/link"
)

// 低速连接仅在桌面设限时分段请求不可变的 LFS 对象和 Release 附件。
// 直接读取整个对象会让旧飞牛先填满每个复用流的接收窗口，挤占上行。
type blobTransport struct {
	base   http.RoundTripper
	pace   *link.Pacer
	digest string
}

var simpleRange = regexp.MustCompile(`^bytes=([0-9]+)-([0-9]*)$`)
var blobRange = regexp.MustCompile(`^bytes ([0-9]+)-([0-9]+)/([0-9]+)$`)
var errBlobPart = errors.New("下载分片与所选对象不一致")

func (b blobTransport) window() int64 {
	rate := int64(b.pace.Rate())
	if rate == 0 || rate > 512 {
		return 0
	}
	return max(16, min(64, rate/5)) << 10
}

func requestedRange(r *http.Request) (int64, int64, bool) {
	const maxEnd = 2<<30 - 1
	if r.Method != "GET" || r.Body != nil && r.Body != http.NoBody {
		return 0, 0, false
	}
	for _, h := range []string{"If-Range", "If-Modified-Since", "If-Unmodified-Since", "If-Match", "If-None-Match"} {
		if len(r.Header.Values(h)) > 0 {
			return 0, 0, false
		}
	}
	values := r.Header.Values("Range")
	if len(values) == 0 {
		return 0, maxEnd, true
	}
	m := simpleRange.FindStringSubmatch(values[0])
	if len(values) != 1 || m == nil {
		return 0, 0, false
	}
	start, e := strconv.ParseInt(m[1], 10, 64)
	if e != nil || start > maxEnd {
		return 0, 0, false
	}
	end := int64(maxEnd)
	if m[2] != "" {
		end, e = strconv.ParseInt(m[2], 10, 64)
	}
	return start, min(end, maxEnd), e == nil && end >= start
}

func (b blobTransport) part(r *http.Request, start, end int64) (*http.Response, int64, error) {
	req := r.Clone(r.Context())
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	res, e := b.base.RoundTrip(req)
	if e != nil || res.StatusCode != http.StatusPartialContent {
		return res, 0, e
	}
	m := blobRange.FindStringSubmatch(res.Header.Get("Content-Range"))
	if m != nil && res.Header.Get("ETag") == `"`+b.digest+`"` && res.Header.Get("Content-Encoding") == "" {
		total, err := strconv.ParseInt(m[3], 10, 64)
		last := min(end, total-1)
		if err == nil && total <= 2<<30 && start <= last && res.ContentLength == last-start+1 &&
			m[1] == strconv.FormatInt(start, 10) && m[2] == strconv.FormatInt(last, 10) {
			return res, total, nil
		}
	}
	res.Body.Close()
	return nil, 0, errBlobPart
}

type blobBody struct {
	*io.PipeReader
	cancel context.CancelFunc
}

func (p blobBody) Close() error {
	p.cancel()
	return p.PipeReader.Close()
}

func (b blobTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	window := b.window()
	start, end, ok := requestedRange(r)
	if window == 0 || !ok || end-start < window || !releaseHash.MatchString(b.digest) {
		return b.base.RoundTrip(r)
	}
	ctx, cancel := context.WithCancel(r.Context())
	req := r.WithContext(ctx)
	first, total, e := b.part(req, start, min(start+window-1, end))
	if e != nil {
		cancel()
		return nil, e
	}
	if first.StatusCode != http.StatusPartialContent {
		// 保留 404、412、416 等原始状态及空对象的 200 响应。
		first.Body = &cancelBody{first.Body, cancel}
		return first, nil
	}
	end = min(end, total-1)
	out := *first
	out.Header = first.Header.Clone()
	out.Request = r
	out.ContentLength = end - start + 1
	out.Header.Set("Content-Length", strconv.FormatInt(out.ContentLength, 10))
	if r.Header.Get("Range") == "" {
		out.StatusCode, out.Status = 200, "200 OK"
		out.Header.Del("Content-Range")
	} else {
		out.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	}
	rd, wr := io.Pipe()
	out.Body = blobBody{rd, cancel}
	// 管道不缓存整块内容。消费者限速时最多提前请求下一片，取消时连同在途请求一起停止。
	go func() {
		defer cancel()
		stop := context.AfterFunc(ctx, func() { wr.CloseWithError(ctx.Err()) })
		defer stop()
		wr.CloseWithError(b.copyParts(wr, req, first, start, end, total))
	}()
	return &out, nil
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error {
	b.cancel()
	return b.ReadCloser.Close()
}

func (b blobTransport) copyParts(w io.Writer, req *http.Request, res *http.Response, off, end, total int64) error {
	for {
		n, err := io.CopyN(w, res.Body, res.ContentLength)
		res.Body.Close()
		if err != nil {
			if err == io.EOF {
				return io.ErrUnexpectedEOF
			}
			return err
		}
		off += n
		if off > end {
			return nil
		}
		if err := req.Context().Err(); err != nil {
			return err
		}
		last := end
		if window := b.window(); window > 0 {
			last = min(end, off+window-1)
		}
		var size int64
		res, size, err = b.part(req, off, last)
		if err != nil {
			return err
		}
		if size != total {
			res.Body.Close()
			return errBlobPart
		}
	}
}
