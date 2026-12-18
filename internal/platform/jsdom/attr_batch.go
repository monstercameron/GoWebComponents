//go:build js && wasm

package jsdom

import (
	"syscall/js"
	"unicode/utf8"

	"github.com/monstercameron/GoWebComponents/v8/internal/runtime"
)

// wasmDOMMutation is deliberately typed. Building a []interface{} with four
// entries per mutation costs more in Go wasm than the JavaScript loop saves.
type wasmDOMMutation struct {
	node   *WASMDOMNode
	parent *WASMDOMNode
	op     byte
	name   string
	value  string
}

// Mutated and batch-bound nodes receive a direct-array integer ID in JS
// (refs[id] = node, zero WeakRef/FinalizationRegistry overhead). Freed nodes
// clear refs[id] = null on removal so detached DOM subtrees remain collectible.
// Commits encode all attribute writes ('a'), attribute removals ('r'), text
// updates ('t'), and child removals ('x') into one ASCII varint payload and
// cross the Go/JS bridge once.
const attrBatchHelperScript = `(() => {
	const g = typeof window !== "undefined" ? window : globalThis;
	if (!g.__gwcBatchV2) {
		g.__gwcBatchV2 = true;
		const refs = [null];
		let tpl = null;
		const ensureTpl = () => {
			if (!tpl) { tpl = document.createElement("template"); }
			return tpl;
		};
		g.__gwcGetRef = (id) => refs[id] || null;
		g.__gwcAttrRegister = (node) => {
			refs.push(node);
			return refs.length - 1;
		};
		g.__gwcAttrRegisterBatch = (...nodes) => {
			const base = refs.length;
			for (let i = 0; i < nodes.length; i++) {
				refs.push(nodes[i]);
			}
			return base;
		};
		g.__gwcBindChildren = (parent, startIndex, count) => {
			if (!parent || count <= 0) { return 0; }
			let n = parent.firstChild;
			for (let s = 0; s < startIndex && n; s++) {
				n = n.nextSibling;
			}
			if (!n) { return 0; }
			const base = refs.length;
			let avail = 0;
			while (n && avail < count) {
				refs.push(n);
				avail++;
				n = n.nextSibling;
			}
			return base * 1048576 + avail;
		};
		g.__gwcBindChildrenByID = (parentID, startIndex, count) => {
			return g.__gwcBindChildren(refs[parentID], startIndex, count);
		};
		g.__gwcAppendHTML = (parent, html) => {
			if (!parent) { return false; }
			const t = ensureTpl();
			t.innerHTML = html;
			parent.appendChild(t.content);
			return true;
		};
		g.__gwcAppendHTMLByID = (parentID, html) => {
			return g.__gwcAppendHTML(refs[parentID], html);
		};
		g.__gwcRemoveTail = (parent, count) => {
			if (!parent) { return false; }
			if (count < 0) {
				parent.textContent = "";
				return true;
			}
			let rem = count;
			while (rem-- > 0 && parent.lastChild) {
				parent.lastChild.remove();
			}
			return true;
		};
		g.__gwcRemoveTailByID = (parentID, count) => {
			return g.__gwcRemoveTail(refs[parentID], count);
		};
		g.__gwcClearChildrenByID = (parentID) => {
			const parent = refs[parentID];
			if (parent) { parent.textContent = ""; }
		};
		g.__gwcAttrFlush = (payload) => {
			let i = 0;
			const len = payload.length;
			const readInt = () => {
				let c = payload.charCodeAt(i++);
				if (c < 64) { return c; }
				let v = c & 63;
				let shift = 6;
				do {
					c = payload.charCodeAt(i++);
					v |= (c & 63) << shift;
					shift += 6;
				} while (c >= 64);
				return v;
			};
			while (i < len) {
				const op = payload.charCodeAt(i++);
				if (op === 102) {
					refs[readInt()] = null;
					continue;
				}
				if (op === 120) {
					const childID = readInt();
					const parentID = readInt();
					const child = refs[childID];
					const parent = refs[parentID];
					if (child && parent && child.parentNode === parent) {
						child.remove();
						refs[childID] = null;
					}
					continue;
				}
				const id = readInt();
				const node = refs[id];
				if (op === 116) {
					const textLen = readInt();
					const text = payload.slice(i, i + textLen);
					i += textLen;
					if (!node) { continue; }
					if (node.nodeType === 3) {
						node.nodeValue = text;
					} else if (text !== "" && node.firstChild && node.firstChild.nodeType === 3 && !node.firstChild.nextSibling) {
						node.firstChild.nodeValue = text;
					} else {
						node.textContent = text;
					}
				} else if (op === 99) {
					const valLen = readInt();
					const value = payload.slice(i, i + valLen);
					i += valLen;
					if (node) {
						if (typeof node.className === "string") {
							node.className = value;
						} else {
							node.setAttribute("class", value);
						}
					}
				} else if (op === 97) {
					const nameLen = readInt();
					const valLen = readInt();
					const name = payload.slice(i, i + nameLen);
					i += nameLen;
					const value = payload.slice(i, i + valLen);
					i += valLen;
					if (node) { node.setAttribute(name, value); }
				} else if (op === 114) {
					const nameLen = readInt();
					const name = payload.slice(i, i + nameLen);
					i += nameLen;
					if (node) { node.removeAttribute(name); }
				}
			}
		};
	}
	if (!g.__gwcRemoveFlush) {
		g.__gwcRemoveFlush = (...pairs) => {
			for (let i = 0; i + 1 < pairs.length; i += 2) {
				const parent = pairs[i];
				const child = pairs[i + 1];
				if (child && child.parentNode === parent) { child.remove(); }
			}
		};
	}
})()`

func (parseA *WASMDOMAdapter) ensureAttrBatchHelpers() bool {
	if parseA.attrHelpersBound {
		return !parseA.attrHelpersFailed
	}
	parseA.attrHelpersBound = true
	defer func() {
		if recover() != nil {
			parseA.attrHelpersFailed = true
		}
	}()
	parseEval := js.Global().Get("eval")
	if parseEval.Type() != js.TypeFunction {
		parseA.attrHelpersFailed = true
		return false
	}
	parseEval.Invoke(attrBatchHelperScript)
	parseGlobal := js.Global()
	parseA.attrRegisterNode = parseGlobal.Get("__gwcAttrRegister")
	parseA.attrRegisterBatch = parseGlobal.Get("__gwcAttrRegisterBatch")
	parseA.attrGetRef = parseGlobal.Get("__gwcGetRef")
	parseA.bindChildrenFn = parseGlobal.Get("__gwcBindChildren")
	parseA.bindChildrenByIDFn = parseGlobal.Get("__gwcBindChildrenByID")
	parseA.appendHTMLFn = parseGlobal.Get("__gwcAppendHTML")
	parseA.appendHTMLByIDFn = parseGlobal.Get("__gwcAppendHTMLByID")
	parseA.removeTailFn = parseGlobal.Get("__gwcRemoveTail")
	parseA.removeTailByIDFn = parseGlobal.Get("__gwcRemoveTailByID")
	parseA.clearChildrenByIDFn = parseGlobal.Get("__gwcClearChildrenByID")
	parseA.attrFlushBatch = parseGlobal.Get("__gwcAttrFlush")
	parseA.removeFlushBatch = parseGlobal.Get("__gwcRemoveFlush")
	if parseA.attrRegisterNode.Type() != js.TypeFunction ||
		parseA.attrRegisterBatch.Type() != js.TypeFunction ||
		parseA.attrGetRef.Type() != js.TypeFunction ||
		parseA.bindChildrenFn.Type() != js.TypeFunction ||
		parseA.attrFlushBatch.Type() != js.TypeFunction {
		parseA.attrHelpersFailed = true
		return false
	}
	return true
}

// getRefNode materializes the underlying js.Value for a batch-registered node
// on demand (only needed when a cold non-batched DOM method reads or mutates it).
func (parseA *WASMDOMAdapter) getRefNode(parseBatchID int) js.Value {
	if parseA == nil || parseBatchID <= 0 || !parseA.ensureAttrBatchHelpers() {
		return js.Null()
	}
	return parseA.attrGetRef.Invoke(parseBatchID)
}

// BindSerializedChildren binds a contiguous run of already-mounted DOM children
// under parseParent starting at parseStartIndex in a single bridge call,
// returning lightweight integer-ID handles with zero per-child js.Value
// materialization or finalizer overhead.
func (parseA *WASMDOMAdapter) BindSerializedChildren(parseParent runtime.DOMNode, parseStartIndex int, parseCount int) []runtime.DOMNode {
	if parseA == nil || parseCount <= 0 || parseStartIndex < 0 || !parseA.ensureAttrBatchHelpers() {
		return nil
	}
	parseParentNode, parseOk := liveWasmNode(parseParent)
	if !parseOk {
		return nil
	}
	var parsePacked float64
	if parseParentNode.batchID > 0 && parseA.bindChildrenByIDFn.Type() == js.TypeFunction {
		parsePacked = parseA.bindChildrenByIDFn.Invoke(parseParentNode.batchID, parseStartIndex, parseCount).Float()
	} else {
		parsePacked = parseA.bindChildrenFn.Invoke(parseParentNode.ensureValue(), parseStartIndex, parseCount).Float()
	}
	if parsePacked <= 0 {
		return nil
	}
	parsePackedInt := int64(parsePacked)
	parseBaseID := int(parsePackedInt / 1048576)
	parseAvail := int(parsePackedInt % 1048576)
	if parseBaseID <= 0 || parseAvail <= 0 {
		return nil
	}
	parseSlab := make([]WASMDOMNode, parseAvail)
	parseOut := make([]runtime.DOMNode, parseAvail)
	for parseI := 0; parseI < parseAvail; parseI++ {
		parseSlab[parseI] = WASMDOMNode{
			batchID: parseBaseID + parseI,
			adapter: parseA,
		}
		parseOut[parseI] = &parseSlab[parseI]
	}
	return parseOut
}

// RemoveTrailingChildren removes the last parseCount direct DOM children from
// parseParent in a single JS bridge call (or clears all children when
// parseCount < 0), avoiding per-child binding and allocation on trailing
// deletions of unbound serialized runs.
func (parseA *WASMDOMAdapter) RemoveTrailingChildren(parseParent runtime.DOMNode, parseCount int) bool {
	if parseA == nil || parseCount == 0 || !parseA.ensureAttrBatchHelpers() {
		return false
	}
	parseParentNode, parseOk := liveWasmNode(parseParent)
	if !parseOk {
		return false
	}
	if parseParentNode.batchID > 0 && parseA.removeTailByIDFn.Type() == js.TypeFunction {
		return parseA.removeTailByIDFn.Invoke(parseParentNode.batchID, parseCount).Bool()
	}
	if parseA.removeTailFn.Type() != js.TypeFunction {
		return false
	}
	return parseA.removeTailFn.Invoke(parseParentNode.ensureValue(), parseCount).Bool()
}

// ReleaseDOMNode queues a detached node's JS batch-table slot to be nulled on
// the next flush so detached subtrees remain collectible by Blink GC.
func (parseA *WASMDOMAdapter) ReleaseDOMNode(parseNode runtime.DOMNode) {
	if parseA == nil {
		return
	}
	if parseWasmNode, parseOk := parseNode.(*WASMDOMNode); parseOk && parseWasmNode != nil && parseWasmNode.batchID > 0 && !parseWasmNode.released {
		parseWasmNode.released = true
		parseA.freeRefIDs = append(parseA.freeRefIDs, parseWasmNode.batchID)
	}
}

func (parseA *WASMDOMAdapter) BeginAttrUpdateBatch() {
	if !parseA.ensureAttrBatchHelpers() {
		return
	}
	parseA.attrBatchActive = true
	clear(parseA.mutationBatchOps)
	parseA.mutationBatchOps = parseA.mutationBatchOps[:0]
}

const denseMutationBatchThreshold = 2

func (parseA *WASMDOMAdapter) EndAttrUpdateBatch() {
	if !parseA.attrBatchActive {
		return
	}
	parseA.attrBatchActive = false
	parseOpCount := len(parseA.mutationBatchOps)
	if parseOpCount == 0 {
		if len(parseA.freeRefIDs) >= 64 {
			parsePayload := parseA.attrBatchPayload[:0]
			for _, parseID := range parseA.freeRefIDs {
				parsePayload = append(parsePayload, 'f')
				parsePayload = appendBatchVarint(parsePayload, parseID)
			}
			parseA.attrBatchPayload = parsePayload
			parseA.freeRefIDs = parseA.freeRefIDs[:0]
			parseA.attrFlushBatch.Invoke(string(parsePayload))
		}
		return
	}
	// A single non-registered attr write stays direct (1 bridge call vs
	// register+flush = 2). A single text write or removal on a registered node
	// still wins through flush (1 bridge call vs 3-5 direct calls).
	if parseOpCount < denseMutationBatchThreshold {
		parseOnly := &parseA.mutationBatchOps[0]
		if parseOnly.node != nil && (parseOnly.node.batchID == 0 || (parseOnly.op == 'x' && (parseOnly.parent == nil || parseOnly.parent.batchID == 0))) {
			parseA.applyMutationDirect(parseOnly)
			clear(parseA.mutationBatchOps)
			parseA.mutationBatchOps = parseA.mutationBatchOps[:0]
			return
		}
	}

	// Register any unregistered nodes in a single variadic batch call instead
	// of one bridge crossing per node.
	parsePendingNodes := parseA.registerBatchNodes[:0]
	parsePendingValues := parseA.registerBatchValues[:0]
	for parseIndex := range parseA.mutationBatchOps {
		parseMutation := &parseA.mutationBatchOps[parseIndex]
		if parseMutation.node != nil && parseMutation.node.batchID == 0 {
			parseMutation.node.batchID = -1
			parsePendingNodes = append(parsePendingNodes, parseMutation.node)
			parsePendingValues = append(parsePendingValues, parseMutation.node.ensureValue())
		}
		if parseMutation.parent != nil && parseMutation.parent.batchID == 0 {
			parseMutation.parent.batchID = -1
			parsePendingNodes = append(parsePendingNodes, parseMutation.parent)
			parsePendingValues = append(parsePendingValues, parseMutation.parent.ensureValue())
		}
	}
	if len(parsePendingNodes) == 1 {
		parsePendingNodes[0].batchID = parseA.attrRegisterNode.Invoke(parsePendingValues[0]).Int()
	} else if len(parsePendingNodes) > 1 {
		parseOffset := 0
		for parseOffset < len(parsePendingNodes) {
			parseChunk := min(len(parsePendingNodes)-parseOffset, 256)
			parseBaseID := parseA.attrRegisterBatch.Invoke(parsePendingValues[parseOffset : parseOffset+parseChunk]...).Int()
			for parseJ := 0; parseJ < parseChunk; parseJ++ {
				parsePendingNodes[parseOffset+parseJ].batchID = parseBaseID + parseJ
			}
			parseOffset += parseChunk
		}
	}
	clear(parsePendingNodes)
	clear(parsePendingValues)
	parseA.registerBatchNodes = parsePendingNodes[:0]
	parseA.registerBatchValues = parsePendingValues[:0]

	parsePayload := parseA.attrBatchPayload[:0]
	for parseIndex := range parseA.mutationBatchOps {
		parsePayload = appendMutationRecord(parsePayload, &parseA.mutationBatchOps[parseIndex])
	}
	for _, parseID := range parseA.freeRefIDs {
		parsePayload = append(parsePayload, 'f')
		parsePayload = appendBatchVarint(parsePayload, parseID)
	}
	parseA.freeRefIDs = parseA.freeRefIDs[:0]
	parseA.attrBatchPayload = parsePayload
	if len(parsePayload) > 0 {
		parseA.attrFlushBatch.Invoke(string(parsePayload))
	}
	clear(parseA.mutationBatchOps)
	parseA.mutationBatchOps = parseA.mutationBatchOps[:0]
}

func (parseA *WASMDOMAdapter) applyMutationDirect(parseMutation *wasmDOMMutation) {
	if parseMutation == nil || parseMutation.node == nil {
		return
	}
	switch parseMutation.op {
	case 'a':
		parseMutation.node.ensureValue().Call("setAttribute", parseMutation.name, parseMutation.value)
	case 'r':
		parseMutation.node.ensureValue().Call("removeAttribute", parseMutation.name)
	case 't':
		parseA.SetTextContent(parseMutation.node, parseMutation.name)
	case 'x':
		if parseMutation.parent != nil {
			parseA.RemoveChild(parseMutation.parent, parseMutation.node)
		}
	}
}

// appendBatchVarint encodes a non-negative integer into 1-3 pure ASCII bytes
// (< 0x80) so UTF-8->UTF-16 conversion is 1:1 and JS decodes values < 64 in a
// single charCodeAt without a loop.
func appendBatchVarint(buf []byte, v int) []byte {
	if v < 64 {
		return append(buf, byte(v))
	}
	for v >= 64 {
		buf = append(buf, byte(0x40|(v&0x3F)))
		v >>= 6
	}
	return append(buf, byte(v))
}

func appendMutationRecord(buf []byte, parseMutation *wasmDOMMutation) []byte {
	if parseMutation.node == nil || parseMutation.node.batchID <= 0 {
		return buf
	}
	switch parseMutation.op {
	case 'x':
		if parseMutation.parent == nil || parseMutation.parent.batchID <= 0 {
			return buf
		}
		buf = append(buf, 'x')
		buf = appendBatchVarint(buf, parseMutation.node.batchID)
		buf = appendBatchVarint(buf, parseMutation.parent.batchID)
		return buf
	case 't':
		buf = append(buf, 't')
		buf = appendBatchVarint(buf, parseMutation.node.batchID)
		buf = appendBatchVarint(buf, jsUTF16Length(parseMutation.name))
		buf = append(buf, parseMutation.name...)
		return buf
	case 'a':
		if parseMutation.name == "class" {
			buf = append(buf, 'c')
			buf = appendBatchVarint(buf, parseMutation.node.batchID)
			buf = appendBatchVarint(buf, jsUTF16Length(parseMutation.value))
			buf = append(buf, parseMutation.value...)
			return buf
		}
		buf = append(buf, 'a')
		buf = appendBatchVarint(buf, parseMutation.node.batchID)
		buf = appendBatchVarint(buf, jsUTF16Length(parseMutation.name))
		buf = appendBatchVarint(buf, jsUTF16Length(parseMutation.value))
		buf = append(buf, parseMutation.name...)
		buf = append(buf, parseMutation.value...)
		return buf
	case 'r':
		buf = append(buf, 'r')
		buf = appendBatchVarint(buf, parseMutation.node.batchID)
		buf = appendBatchVarint(buf, jsUTF16Length(parseMutation.name))
		buf = append(buf, parseMutation.name...)
		return buf
	}
	return buf
}

func jsUTF16Length(parseValue string) int {
	for parseI := 0; parseI < len(parseValue); parseI++ {
		if parseValue[parseI] >= utf8.RuneSelf {
			return jsUTF16LengthSlow(parseValue, parseI)
		}
	}
	return len(parseValue)
}

func jsUTF16LengthSlow(parseValue string, parsePrefix int) int {
	parseLength := parsePrefix
	parseRest := parseValue[parsePrefix:]
	for len(parseRest) > 0 {
		parseRune, parseSize := utf8.DecodeRuneInString(parseRest)
		parseRest = parseRest[parseSize:]
		parseLength++
		if parseRune > 0xffff {
			parseLength++
		}
	}
	return parseLength
}

func (parseA *WASMDOMAdapter) queueAttrWrite(parseNode *WASMDOMNode, parseOp byte, parseName, parseValue string) bool {
	if !parseA.attrBatchActive {
		return false
	}
	parseA.mutationBatchOps = append(parseA.mutationBatchOps, wasmDOMMutation{node: parseNode, op: parseOp, name: parseName, value: parseValue})
	return true
}

func (parseA *WASMDOMAdapter) queueTextWrite(parseNode *WASMDOMNode, parseText string) bool {
	if !parseA.attrBatchActive {
		return false
	}
	parseA.mutationBatchOps = append(parseA.mutationBatchOps, wasmDOMMutation{node: parseNode, op: 't', name: parseText})
	return true
}

func (parseA *WASMDOMAdapter) queueChildRemoval(parseParent, parseChild *WASMDOMNode) bool {
	if !parseA.attrBatchActive {
		return false
	}
	parseChild.released = true
	parseA.mutationBatchOps = append(parseA.mutationBatchOps, wasmDOMMutation{node: parseChild, parent: parseParent, op: 'x'})
	return true
}

var _ runtime.DOMAdapter = (*WASMDOMAdapter)(nil)
