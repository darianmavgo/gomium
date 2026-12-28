package js

import "testing"

// TestCrossRealmPrototypeGetters verifies that DOM getters and methods obtained
// from an iframe's realm (iframe.contentWindow.Node.prototype, Element.prototype,
// ShadowRoot.prototype) succeed when invoked via .call() on nodes from the
// outer document. Live sites such as YouTube (m=late,app BKf/Jl) rely on this
// pattern to read unpatched native accessors without throwing Illegal invocation.
func TestCrossRealmPrototypeGetters(t *testing.T) {
	rt := fidelityRuntime(t, uaChrome, nil)
	got := evalString(t, rt, `(() => {
		const host = document.createElement("div");
		host.id = "box";
		const span = document.createElement("span");
		span.textContent = "hello";
		host.appendChild(span);
		document.body.appendChild(host);

		const sr = host.attachShadow({ mode: "open" });
		const inner = document.createElement("p");
		inner.textContent = "shadow";
		sr.appendChild(inner);

		const f = document.createElement("iframe");
		document.body.appendChild(f);
		const cw = f.contentWindow;
		const callGet = (ctor, obj, prop) => Object.getOwnPropertyDescriptor(cw[ctor].prototype, prop).get.call(obj);

		const res = {
			nodeType: callGet("Node", host, "nodeType"),
			nodeName: callGet("Node", host, "nodeName"),
			parentTag: callGet("Node", host, "parentNode").tagName,
			parentElTag: callGet("Node", host, "parentElement").tagName,
			childCount: callGet("Node", host, "childNodes").length,
			text: callGet("Node", host, "textContent"),
			isConn: callGet("Node", host, "isConnected"),
			containsSpan: cw.Node.prototype.contains.call(host, host.firstChild),
			rootIsDoc: cw.Node.prototype.getRootNode.call(host) === document,
			srSame: callGet("Element", host, "shadowRoot") === sr,
			qsTag: cw.Element.prototype.querySelector.call(host, "span").tagName,
			qsaLen: cw.Element.prototype.querySelectorAll.call(host, "span").length,
			childrenLen: callGet("Element", host, "children").length,
			srHostSame: callGet("ShadowRoot", sr, "host") === host,
			srMode: callGet("ShadowRoot", sr, "mode"),
		};
		document.body.removeChild(f);
		return JSON.stringify(res);
	})()`)
	want := `{"nodeType":1,"nodeName":"DIV","parentTag":"BODY","parentElTag":"BODY","childCount":1,"text":"hello","isConn":true,"containsSpan":true,"rootIsDoc":true,"srSame":true,"qsTag":"SPAN","qsaLen":1,"childrenLen":1,"srHostSame":true,"srMode":"open"}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}
