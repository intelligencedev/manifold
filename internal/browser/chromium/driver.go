// Package chromium implements an isolated headless browser per binding.
// No desktop fallback or DevTools endpoint supplied by a model.
package chromium

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"manifold/internal/browser"
)

type Driver struct {
	shell   string
	mu      sync.Mutex
	tabs    map[string]*tab
	fixture string // only tests in this package can authorize a private fixture
}
type tab struct {
	records                    records
	failed, blocked, dialogs   atomic.Uint64
	fields                     map[string]draftField
	fieldDoc                   string
	receipt                    editReceipt
	links                      map[string]string
	ctx                        context.Context
	close                      func()
	site, document, generation string
}

func New(path string) (*Driver, error) {
	path, err := filepath.EvalSymlinks(path)
	if err != nil || !filepath.IsAbs(path) || filepath.Base(path) != "chrome-headless-shell" {
		return nil, browser.Unavailable
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 || info.Mode().Perm()&0002 != 0 {
		return nil, browser.Unavailable
	}
	return &Driver{shell: path, tabs: make(map[string]*tab)}, nil
}
func (d *Driver) Release(id string) {
	d.mu.Lock()
	t := d.tabs[id]
	delete(d.tabs, id)
	d.mu.Unlock()
	if t != nil {
		t.close()
	}
}
func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, s := range []string{"100.64.0.0/10", "198.18.0.0/15", "192.0.0.0/24", "192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", "0.0.0.0/8", "240.0.0.0/4", "64:ff9b::/96", "2001:db8::/32", "2002::/16"} {
		if netip.MustParsePrefix(s).Contains(ip) {
			return false
		}
	}
	return true
}

// Resolve once, then pin all TCP dials. The browser gets no general proxy.
func boundary(ctx context.Context, site string, fixture bool) (string, func(), error) {
	u, err := url.Parse(site)
	if err != nil || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Hostname() == "" {
		return "", nil, browser.Denied
	}
	port := u.Port()
	if !fixture && (u.Scheme != "https" || port != "" && port != "443") {
		return "", nil, browser.Denied
	}
	if port == "" {
		port = "443"
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
	if err != nil || len(ips) == 0 {
		return "", nil, browser.Unavailable
	}
	for _, ip := range ips {
		if !public(ip) && !(fixture && ip.IsLoopback()) {
			return "", nil, browser.Denied
		}
	}
	addr := net.JoinHostPort(ips[0].String(), port)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	life, cancel := context.WithCancel(context.Background())
	dial := net.Dialer{Timeout: 5 * time.Second}
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deny := func() { http.Error(w, "blocked", http.StatusForbidden) }
		if fixture && r.Method == "GET" && r.URL.Scheme == "http" && r.URL.Host == u.Host && r.Host == u.Host {
			r.URL.Host = addr
			r.RequestURI = ""
			transport := &http.Transport{DisableKeepAlives: true, ResponseHeaderTimeout: 5 * time.Second}
			resp, e := transport.RoundTrip(r)
			if e != nil {
				deny()
				return
			}
			defer resp.Body.Close()
			for k, v := range resp.Header {
				w.Header()[k] = v
			}
			w.WriteHeader(resp.StatusCode)
			io.Copy(w, resp.Body)
			return
		}
		if u.Scheme != "https" || r.Method != "CONNECT" || !strings.EqualFold(r.Host, net.JoinHostPort(u.Hostname(), port)) {
			deny()
			return
		}
		dst, e := dial.DialContext(life, "tcp", addr)
		if e != nil {
			deny()
			return
		}
		defer dst.Close()
		src, buf, e := w.(http.Hijacker).Hijack()
		if e != nil {
			return
		}
		defer src.Close()
		stop := context.AfterFunc(life, func() { src.Close(); dst.Close() })
		defer stop()
		fmt.Fprint(src, "HTTP/1.1 200 Connection Established\r\n\r\n")
		go func() { io.Copy(dst, buf); dst.Close() }()
		io.Copy(src, dst)
	})
	go server.Serve(ln)
	return "http://" + ln.Addr().String(), func() { cancel(); server.Close() }, nil
}

func (d *Driver) create(ctx context.Context, b browser.Binding) (*tab, error) {
	proxy, shutdown, e := boundary(ctx, b.Origin, d.fixture != "" && d.fixture == b.Origin)
	if e != nil {
		return nil, e
	}
	dir, e := os.MkdirTemp("", "manifold-tab-")
	if e != nil {
		shutdown()
		return nil, e
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(d.shell), chromedp.Headless,
		chromedp.UserDataDir(dir), chromedp.ProxyServer(proxy), chromedp.Flag("proxy-bypass-list", "<-loopback>"),
		chromedp.Flag("host-resolver-rules", "MAP * ~NOTFOUND, EXCLUDE 127.0.0.1"),
		chromedp.Flag("disable-popup-blocking", false), chromedp.Flag("disable-quic", true),
		chromedp.Flag("force-webrtc-ip-handling-policy", "disable_non_proxied_udp"))
	allocCtx, free := chromedp.NewExecAllocator(context.Background(), opts...)
	tabCtx, closeTab := chromedp.NewContext(allocCtx)
	t := &tab{ctx: tabCtx, site: b.Origin}
	t.close = sync.OnceFunc(func() { shutdown(); closeTab(); free(); os.RemoveAll(dir) })
	// First Run binds the browser process lifetime to tabCtx, never to a single tool call.
	stop := context.AfterFunc(ctx, func() { closeTab() })
	chromedp.ListenTarget(tabCtx, func(ev any) {
		switch v := ev.(type) {
		case *network.EventLoadingFailed:
			t.failed.Add(1)
		case *fetch.EventRequestPaused:
			go func() {
				u, err := url.Parse(v.Request.URL)
				if err != nil || u.User != nil || u.Scheme+"://"+strings.ToLower(u.Host) != b.Origin || (v.Request.Method != "GET" && v.Request.Method != "HEAD") {
					t.blocked.Add(1)
					_ = chromedp.Run(tabCtx, fetch.FailRequest(v.RequestID, network.ErrorReasonBlockedByClient))
					return
				}
				_ = chromedp.Run(tabCtx, fetch.ContinueRequest(v.RequestID))
			}()
		case *page.EventJavascriptDialogOpening:
			t.dialogs.Add(1)
			go func() { _ = chromedp.Run(tabCtx, page.HandleJavaScriptDialog(false)) }()
		}
	})
	err := chromedp.Run(tabCtx, chromedp.EmulateViewport(1280, 800), network.Enable(), network.SetBypassServiceWorker(true), page.SetInterceptFileChooserDialog(true), fetch.Enable(), cdpbrowser.SetDownloadBehavior(cdpbrowser.SetDownloadBehaviorBehaviorDeny))
	if !stop() || err != nil {
		t.close()
		return nil, browser.Unavailable
	}
	return t, nil
}

const snapshot = `(() => {` + draftHelpers + `
 const rows=[], seen=new Set()
 let sensitive=false
 let budget=5000
 function visit(root,scope){
   if(seen.has(root)||rows.length>=80||budget<=0)return
   seen.add(root)
   if(root.querySelector('input[type=password],input[autocomplete=one-time-code],input[autocomplete^=cc-]'))sensitive=true
   const tree=document.createTreeWalker(root,NodeFilter.SHOW_ELEMENT)
   for(let el=tree.nextNode();el&&budget-->0;el=tree.nextNode()){
    if(rows.length>=80)break
    if(el.shadowRoot)visit(el.shadowRoot,scope+'shadow/')
    if(el.tagName==='IFRAME'){
      let frame;try{frame=el.contentDocument}catch{}
      if(frame)visit(frame,scope+'frame/')
      else rows.push({text:'[protected frame omitted]'})
    }
    if(!el.matches('h1,h2,h3,p,li,td,th,button,a,input,textarea,select,[role]')||!el.getClientRects().length)continue
    if(el.matches('input[type=password],input[type=hidden]')||el.closest('[inert],[aria-hidden=true]'))continue
    const box=el.getBoundingClientRect()
    if(box.bottom<0||box.top>innerHeight||!el.checkVisibility({opacityProperty:true,visibilityProperty:true}))continue
    if(el.matches('input,textarea,select')){
     const field=describe(el)
     if(field)rows.push({text:field.kind+' '+field.label,field:{ref:field.ref,label:field.label,kind:field.kind}})
     continue
    }
    const label=(el.getAttribute('aria-label')||el.labels?.[0]?.innerText||el.innerText||el.getAttribute('placeholder')||'').trim()
    let href=''
    if(el.localName==='a'&&el.origin===location.origin&&!el.download&&el.href.length<4096&&!el.search&&!el.username&&!el.password)href=el.href
    if(label)rows.push({text:scope+el.localName+' '+label.slice(0,240),href})
   }
 }
 visit(document,'')
 return {origin:location.origin,rows,sensitive,generation:String(performance.timeOrigin)+'|'+location.href.slice(0,4096)}
})()`

type snapshotView struct {
	Sensitive          bool
	Origin, Generation string
	Rows               []struct {
		Text, Href string
		Field      draftField
	}
}

func (v snapshotView) render(doc string) (string, map[string]string) {
	links := make(map[string]string)
	var lines []string
	for _, row := range v.Rows {
		label := strings.Join(strings.Fields(row.Text), " ")
		if row.Field.Ref != "" {
			label = "[" + row.Field.Ref + "] " + label
		}
		if row.Href != "" {
			key := sha256.Sum256([]byte(doc + "\x00" + label + "\x00" + row.Href))
			ref := fmt.Sprintf("l%x", key[:10])
			links[ref] = row.Href
			label = "[" + ref + "] " + label
		}
		lines = append(lines, label)
	}
	return strings.Join(lines, "\n"), links
}

// The service serializes actions on a binding. Review lookups can still
// arrive while a new document loads or an observation returns stale.
func (d *Driver) newDocument(t *tab) {
	d.mu.Lock()
	defer d.mu.Unlock()
	t.document = rand.Text()
	t.links = nil
	t.fields = nil
	t.fieldDoc = ""
	t.receipt = editReceipt{}
}

func (d *Driver) Execute(ctx context.Context, b browser.Binding, c browser.Command, op string) (browser.Output, error) {
	var out browser.Output
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if b.ID == "" {
		return out, browser.Denied
	}
	d.mu.Lock()
	t := d.tabs[b.ID]
	d.mu.Unlock()
	if c.Action == "open" {
		u, e := url.Parse(c.URL)
		if e != nil || u.User != nil || u.Scheme+"://"+strings.ToLower(u.Host) != b.Origin {
			return out, browser.Denied
		}
		if t == nil {
			t, e = d.create(ctx, b)
			if e != nil {
				return out, e
			}
			d.mu.Lock()
			if ctx.Err() != nil || d.tabs[b.ID] != nil {
				d.mu.Unlock()
				t.close()
				return out, browser.Stale
			}
			d.tabs[b.ID] = t
			d.mu.Unlock()
		}
	}
	if t == nil || t.site != b.Origin || c.Document != "" && c.Document != t.document {
		return out, browser.Stale
	}
	call, cancel := context.WithCancel(t.ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	switch c.Action {
	case "fill", "select":
		return d.edit(call, t, b, c, op)
	case "open":
		if e := chromedp.Run(call, chromedp.Navigate(c.URL), chromedp.WaitReady("body")); e != nil {
			return out, e
		}
		d.newDocument(t)
	case "scroll", "follow":
		var check snapshotView
		if c.Document == "" || chromedp.Run(call, isolated(snapshot, &check)) != nil || check.Origin != b.Origin || check.Generation != t.generation {
			return out, browser.Stale
		}
		if c.Action == "scroll" {
			if len(c.Values) != 1 {
				return out, browser.Invalid
			}
			delta := 640
			if c.Values[0] == "up" {
				delta = -640
			} else if c.Values[0] != "down" {
				return out, browser.Invalid
			}
			if err := chromedp.Run(call, isolated(fmt.Sprintf("window.scrollBy(0,%d)", delta), nil)); err != nil {
				return out, err
			}
		} else {
			_, links := check.render(t.document)
			href := links[c.Ref]
			u, err := url.Parse(href)
			if href == "" || t.links[c.Ref] != href || err != nil || u.User != nil || u.Scheme+"://"+strings.ToLower(u.Host) != b.Origin {
				return out, browser.Stale
			}
			if err = chromedp.Run(call, chromedp.Navigate(href), chromedp.WaitReady("body")); err != nil {
				return out, err
			}
			d.newDocument(t)
			t.generation = ""
		}
	case "observe", "capture", "diagnostics", "extract":
	case "wait":
		if len(c.Values) != 1 {
			return out, browser.Invalid
		}
	default:
		return out, browser.Unavailable
	}
	var view snapshotView
	for {
		if e := chromedp.Run(call, isolated(snapshot, &view)); e != nil {
			return out, e
		}
		if view.Origin != b.Origin {
			return out, browser.Denied
		}
		if t.generation != "" && t.generation != view.Generation && c.Action != "open" {
			d.newDocument(t)
			t.generation = view.Generation
			if c.Document != "" {
				return out, browser.Stale
			}
		}
		t.generation = view.Generation
		out.Text, t.links = view.render(t.document)
		if c.Action != "wait" || strings.Contains(out.Text, c.Values[0]) {
			break
		}
		select {
		case <-call.Done():
			return out, call.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	out.Document = t.document
	out.Partial = len(view.Rows) >= 80
	if c.Action == "extract" {
		var rows pageRows
		if c.Document == "" || chromedp.Run(call, isolated(inventory, &rows)) != nil || rows.Origin != b.Origin || rows.Generation != view.Generation {
			return browser.Output{}, browser.Stale
		}
		out.Text = t.records.extract(t.document, rows)
		out.Partial = true
	}
	if c.Action == "diagnostics" {
		out.Text = fmt.Sprintf("Target totals: %d failed requests, %d policy blocks, %d dismissed dialogs", t.failed.Load(), t.blocked.Load(), t.dialogs.Load())
	}
	d.mu.Lock()
	t.fields = make(map[string]draftField)
	t.fieldDoc = t.document
	for _, row := range view.Rows {
		if row.Field.Ref != "" {
			t.fields[row.Field.Ref] = row.Field
		}
	}
	d.mu.Unlock()

	if c.Action == "capture" {
		if view.Sensitive {
			return browser.Output{}, browser.Denied
		}
		var after snapshotView
		if e := chromedp.Run(call, chromedp.CaptureScreenshot(&out.PNG), isolated(snapshot, &after)); e != nil {
			return browser.Output{}, e
		}
		if after.Sensitive || after.Origin != view.Origin || after.Generation != view.Generation || len(out.PNG) > 12<<20 {
			return browser.Output{}, browser.Stale
		}
	}
	return out, nil
}
