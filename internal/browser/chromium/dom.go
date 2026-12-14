package chromium

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"manifold/internal/browser"
)

// Keep DOM references and the built-in observation code isolated from page
// globals. Commands can only supply JSON data to fixed operations.
func isolated(expr string, out any) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		tree, err := page.GetFrameTree().Do(ctx)
		if err != nil {
			return err
		}
		world, err := page.CreateIsolatedWorld(tree.Frame.ID).WithWorldName("manifold-observer").Do(ctx)
		if err != nil {
			return err
		}
		return chromedp.Evaluate(expr, out, func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithContextID(world) }).Do(ctx)
	})
}

const draftHelpers = `
// Never authorize an edit using a truncated location from a snapshot.
const samePage=(site,generation)=>location.origin===site&&String(performance.timeOrigin)+'|'+location.href===generation
const fields=globalThis.__manifoldFields??=new WeakMap()
function describe(el){
 if(el.ownerDocument!==document||!el.isConnected||el.disabled||el.readOnly||
    !el.matches('input[type=text],input[type=search],textarea,select:not([multiple])')||
    el.closest('[hidden],[inert],[aria-hidden=true]')||
    !el.checkVisibility({opacityProperty:true,visibilityProperty:true}))return null
 const label=(el.getAttribute('aria-label')||el.labels?.[0]?.innerText||el.getAttribute('placeholder')||'').trim()
 if(!label||label.length>120||/[\u202a-\u202e\u2066-\u2069]/.test(label)||/password|passcode|one.time|credit|card|secret|token|login|auth|otp|cvv|pin|account|e.mail|phone|address/i.test([label,el.autocomplete,el.name,el.id].join(' ')))return null
 const box=el.getBoundingClientRect()
 const x=box.left+box.width/2,y=box.top+box.height/2
 if(document.elementFromPoint(x,y)!==el)return null
 const stamp=JSON.stringify([el.name,el.type,label,el.form?.action,el.value,x,y,el.localName==='select'?[...el.options].map(o=>[o.value,o.text,o.disabled]):null])
 let f=fields.get(el)
 if(!f||f.stamp!==stamp){
  f={stamp,ref:crypto.randomUUID(),label,kind:el.localName==='select'?'select':'fill'}
  fields.set(el,f)
 }
 return f
}
`

type draftField struct{ Ref, Label, Kind string }
type editReceipt struct{ Document, Operation, Ref, Value string }

func (d *Driver) Describe(b browser.Binding, c browser.Command) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	t := d.tabs[b.ID]
	if !b.Write || t == nil || t.site != b.Origin || t.fieldDoc != c.Document || len(c.Values) != 1 || len(c.Values[0]) > 256 {
		return "", browser.Denied
	}
	f, ok := t.fields[c.Ref]
	if !ok || f.Kind != c.Action {
		return "", browser.Stale
	}
	return f.Label, nil
}

func (d *Driver) edit(ctx context.Context, t *tab, b browser.Binding, c browser.Command, op string) (browser.Output, error) {
	if _, err := d.Describe(b, c); err != nil {
		return browser.Output{}, err
	}
	if op == "" || t.document != c.Document {
		return browser.Output{}, browser.Stale
	}
	data, _ := json.Marshal([]string{b.Origin, t.generation, c.Ref, c.Values[0], c.Action})
	const script = `(() => {
 %s
 const [site,generation,ref,value,kind]=%s
 if(!samePage(site,generation))return ''
 for(const el of document.querySelectorAll('input,textarea,select')){
   const f=describe(el)
   if(!f||f.ref!==ref||f.kind!==kind)continue
   if(kind==='select'&&![...el.options].some(o=>o.value===value&&!o.disabled))return ''
   el.value=value
   el.dispatchEvent(new Event('input',{bubbles:true}))
   el.dispatchEvent(new Event('change',{bubbles:true}))
   return samePage(site,generation)?(describe(el)?.ref||''):''
 }
 return ''
})()`
	var ref string
	if err := chromedp.Run(ctx, isolated(fmt.Sprintf(script, draftHelpers, data), &ref)); err != nil || ref == "" {
		return browser.Output{}, browser.Unknown
	}
	d.mu.Lock()
	t.receipt = editReceipt{c.Document, op, ref, c.Values[0]}
	d.mu.Unlock()
	return browser.Output{}, nil
}

// Verify checks the current field independently. This is evidence of a local
// draft value only. No inference about submission, persistence or autosave.
func (d *Driver) Verify(ctx context.Context, b browser.Binding, id string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	d.mu.Lock()
	t := d.tabs[b.ID]
	if t == nil || !b.Write || id == "" || t.receipt.Operation != id || t.site != b.Origin {
		d.mu.Unlock()
		return false, browser.Unknown
	}
	receipt := t.receipt
	d.mu.Unlock()
	if t.document != receipt.Document {
		return false, browser.Stale
	}
	args, _ := json.Marshal([]string{receipt.Ref, receipt.Value, b.Origin, t.generation})
	expr := fmt.Sprintf(`(()=>{%s
 const [ref,value,site,generation]=%s
 return samePage(site,generation)&&[...document.querySelectorAll('input,textarea,select')].some(el=>describe(el)?.ref===ref&&el.value===value)
 })()`, draftHelpers, args)
	call, cancel := context.WithCancel(t.ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	var ok bool
	err := chromedp.Run(call, isolated(expr, &ok))
	return ok, err
}
