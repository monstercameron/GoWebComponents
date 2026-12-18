package runtime

import "strings"

// htmlSubtreeDOMAdapter is the optional capability for mounting one serialized
// HTML subtree in a single bridge call (browser adapter only; the mock and
// node environments fall back to per-node creation).
type htmlSubtreeDOMAdapter interface {
	CreateHTMLSubtree(parseHTML string) DOMNode
}

// serializedMountMinHosts gates the serialized strategy to subtrees where one
// parse beats per-node template creation; tiny mounts stay on the per-node
// path, which is already one bridge call per node.
const serializedMountMinHosts = 3

// serializedMountReshapedTags are tags whose CONTENT MODEL an HTML parser
// enforces by rewriting the tree, which makes them unsafe to mount from a
// serialized string.
//
// bindSerializedSubtree zips fiber children against parsed DOM children by
// POSITION, on the assumption that the parser returns exactly the structure the
// serializer emitted. A parser makes no such promise. It promises a CONFORMING
// tree, and it will insert, move, or drop nodes to get one. Three cases,
// measured against the per-node mount in
// TestSerializedMountSurvivesParserNormalization:
//
//	<table><tr>…      an implicit <tbody> is inserted, so every <tr> fiber binds
//	                  to the tbody and each later update writes the wrong node
//	<p><div>…         the <p> is closed early and the div promoted to a sibling;
//	                  the observed result duplicated the content
//	<select><div>…    the stray element is dropped and replaced by a text node
//
// None of these error. The DOM is simply not the one the component described,
// and every subsequent update compounds it.
//
// Verifying after the parse was the alternative and is rejected on cost: the
// bind walk already spends two bridge crossings per node, and reading each
// node's tag to check it would add a third, erasing the reason this path
// exists. Refusing the shapes costs nothing and cannot be wrong about the ones
// it names.
func isSerializedMountReshapedTag(parseTag string) bool {
	switch parseTag {
	case "table", "thead", "tbody", "tfoot", "tr", "td", "th", "caption", "colgroup", "col",
		"select", "optgroup", "option", "datalist", "html", "head", "body", "frameset", "frame", "template", "form":
		return true
	default:
		return false
	}
}

// serializedMountNonNestingTags cannot contain themselves at any depth.
//
// The parser implies an end tag for the open one and promotes the inner element
// to a sibling, so the fiber tree and the parsed tree disagree about depth from
// that point down. Found by sweeping parent/child combinations rather than by
// reading the spec — li>li and a>a both survived a hand-written blocklist that
// already covered tables, selects, and paragraphs, which is the argument for
// keeping that sweep.
//
// Depth matters: <a><div><a> is nested just as <a><a> is, so this is checked
// against every ancestor inside the serialized subtree rather than the parent.
// Ancestors OUTSIDE it are irrelevant — the fragment is parsed standalone, so
// an <a> already in the document cannot affect it.
func isSerializedMountNonNestingTag(parseTag string) bool {
	switch parseTag {
	case "a", "li", "dt", "dd", "button", "nobr", "p":
		return true
	default:
		return false
	}
}

// serializedMountSVGTags mirrors the adapter-side SVG routing: template
// innerHTML parses in the HTML namespace, so SVG subtrees must keep the
// per-node createElementNS path.
func isSerializedMountSVGTag(parseTag string) bool {
	switch parseTag {
	case "svg", "g", "defs", "use", "symbol", "marker", "path", "rect", "circle", "ellipse", "line",
		"polyline", "polygon", "tspan", "clippath", "mask", "pattern", "image", "foreignobject",
		"lineargradient", "radialgradient", "stop":
		return true
	default:
		return false
	}
}

// shouldDeferHostDomToCommit reports whether one render-phase host fiber may
// leave its DOM null so commit can attempt a serialized whole-subtree mount.
// Deferral is always safe: the commit placement branch creates per-node DOM
// for any fiber that still has none.
//
// NOTE(perf A/B 2026-07-04): measured against the per-node prepared+batched
// path in the Example 201 browser harness. End-to-end DOM-ready is within
// run noise; the phase probe shows diff+commit creation cost consistently
// 3-15% lower on every mount scenario, and a 200-row list mounts in one
// bridge call instead of one per node. Kept for the consistent direction
// and call-count scaling; do not expect large end-to-end wins from it.
func (parseRt *Runtime) shouldDeferHostDomToCommit(parseFiber *Fiber) bool {
	if parseRt == nil || parseFiber == nil || parseFiber.effectTag != effectTagPlacement {
		return false
	}
	if _, parseOk := parseRt.domAdapter.(htmlSubtreeDOMAdapter); !parseOk {
		return false
	}
	// Plain text nodes defer too: a serialized parent inlines them (mixed
	// text+element children are the deep-tree shape), and any that end up
	// outside a serialized subtree are created by the commit placement
	// branch instead — same bridge call, later.
	if parseTag, parseOk := parseFiber.typeOf.(string); parseOk && parseTag == "TEXT_ELEMENT" {
		return true
	}
	return isSerializableHostFiber(parseFiber) && !parseFiber.fineGrained &&
		len(parseFiber.getEventCallbacks()) == 0
}

// isSerializableHostFiber reports whether one host fiber's DOM state is fully
// described by getHostAttrs, so a serialized mount produces exactly what the
// per-node path would have produced.
//
// The typed fast lane (props == nil) qualifies by construction. The MAP lane
// qualifies too, and that is the case that matters: isCompactHostProps already
// means every prop resolved to a plain string attribute captured in
// getHostAttrs — a non-string value or a special property clears it. Gating on
// isFastLaneCompactFiber instead excluded every element built through
// html.Props{...}, which is nearly all real application markup and all of the
// Example 201 content render, so those subtrees never reached the one-call
// mount that already existed for them.
//
// Only two prop kinds are dropped without clearing isCompactHostProps:
// "children", which needs no attribute, and a DOM ref, which needs the node —
// a ref-bearing fiber must take the per-node path or its ref is never filled.
func isSerializableHostFiber(parseFiber *Fiber) bool {
	if parseFiber == nil || !parseFiber.isCompactHostProps || parseFiber.hasCompactSpecialProps {
		return false
	}
	if parseFiber.props == nil {
		return true
	}
	_, hasRef := parseFiber.props[DOMRefKey]
	return !hasRef
}

// writeSerializedAttrsRoundTrip writes compact attributes only when every one
// survives the SSR writer byte-for-byte.
//
// writeSSRCompactAttrs silently DROPS names it rejects and REWRITES url-bearing
// values. Both are correct for SSR and wrong here: the per-node mount path
// calls SetAttribute with the raw name and value, so a subtree containing
// either case would land in the DOM differently depending on which strategy
// commit happened to pick — and which it picks depends on host count and
// sibling grouping, not on anything the author wrote. Rejecting those subtrees
// keeps the two paths identical. Map-lane attribute names come from user maps
// (data-*, aria-*, spread props), so this is reachable input, not paranoia.
//
// Validation and emission deliberately share this pass. The serialized mount
// path used to validate here and then call writeSSRCompactAttrs, which sorted,
// normalized, and validated every name a second time. Large append runs spend
// enough time in this wasm loop for that duplicate safety check to dominate.
// htmlEscapeTable marks the 5 HTML-escapable bytes in a 256-byte lookup table
// so the hot loop does a single indexed load with zero switch overhead on
// spaces, hyphens, digits, slashes, and UTF-8 bytes.
var htmlEscapeTable = [256]uint8{
	'&':  1,
	'\'': 2,
	'<':  3,
	'>':  4,
	'"':  5,
}

var htmlEscapeStrings = [6]string{
	"",
	"&amp;",
	"&#39;",
	"&lt;",
	"&gt;",
	"&#34;",
}

// isLowerASCIIAlphaNumDash reports whether s is non-empty and consists solely
// of lowercase ASCII letters, digits, or '-' (true for 99.9% of HTML tags).
func isLowerASCIIAlphaNumDash(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
			continue
		}
		return false
	}
	return true
}

// isLowerASCIIAttrName reports whether s is non-empty and consists solely of
// lowercase ASCII letters, digits, '-', '_', or ':' — skipping strings.ToLower
// and full SSR validation for the dominant compact-attr path.
func isLowerASCIIAttrName(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == ':' {
			continue
		}
		return false
	}
	return true
}

// mayBeURLBearingAttr is a fast first-byte filter for urlBearingSSRAttr so
// common attributes like "class", "id", "data-*", "aria-*", "role", "title"
// never enter strings.ToLower or the full switch.
func mayBeURLBearingAttr(name string) bool {
	if len(name) < 3 {
		return false
	}
	switch name[0] {
	case 'h':
		return name == "href"
	case 's':
		return name == "src" || name == "srcdoc"
	case 'a':
		return name == "action"
	case 'f':
		return name == "formaction"
	case 'p':
		return name == "poster"
	case 'c':
		return name == "cite"
	case 'd':
		return name == "data"
	case 'x':
		return name == "xlink:href"
	default:
		return false
	}
}

// appendSerializedAttrsRoundTrip appends compact attributes into buf only when
// every attribute survives the SSR writer byte-for-byte.
func appendSerializedAttrsRoundTrip(buf []byte, parseAttrs []HostAttr) ([]byte, bool) {
	if len(parseAttrs) == 0 {
		return buf, true
	}
	if len(parseAttrs) == 1 {
		parseAttr := parseAttrs[0]
		parseName := compactAttrPropName(parseAttr.Name)
		if isEmptyEquivalentAttr(parseName, parseAttr.Value) {
			return buf, true
		}
		if !isLowerASCIIAttrName(parseName) {
			parseName = normalizeSSRAttrName(parseName)
			if !isValidSSRAttrName(parseName) {
				return buf, false
			}
		}
		if mayBeURLBearingAttr(parseName) && sanitizeSSRURLValue(parseAttr.Value) != parseAttr.Value {
			return buf, false
		}
		buf = append(buf, ' ')
		buf = append(buf, parseName...)
		buf = append(buf, '=', '"')
		buf = appendSerializedEscapedBytes(buf, parseAttr.Value)
		buf = append(buf, '"')
		return buf, true
	}

	var parseStorage [16]HostAttr
	parsePairs := parseStorage[:0]
	for _, parseAttr := range parseAttrs {
		parseName := compactAttrPropName(parseAttr.Name)
		if isEmptyEquivalentAttr(parseName, parseAttr.Value) {
			continue
		}
		if !isLowerASCIIAttrName(parseName) {
			parseName = normalizeSSRAttrName(parseName)
			if !isValidSSRAttrName(parseName) {
				return buf, false
			}
		}
		if mayBeURLBearingAttr(parseName) && sanitizeSSRURLValue(parseAttr.Value) != parseAttr.Value {
			return buf, false
		}
		parsePairs = append(parsePairs, HostAttr{Name: parseName, Value: parseAttr.Value})
	}
	for parseIndex := 1; parseIndex < len(parsePairs); parseIndex++ {
		parsePair := parsePairs[parseIndex]
		parseSlot := parseIndex
		for parseSlot > 0 && parsePairs[parseSlot-1].Name > parsePair.Name {
			parsePairs[parseSlot] = parsePairs[parseSlot-1]
			parseSlot--
		}
		parsePairs[parseSlot] = parsePair
	}
	for _, parsePair := range parsePairs {
		buf = append(buf, ' ')
		buf = append(buf, parsePair.Name...)
		buf = append(buf, '=', '"')
		buf = appendSerializedEscapedBytes(buf, parsePair.Value)
		buf = append(buf, '"')
	}
	return buf, true
}

// writeSerializedAttrsRoundTrip appends serialized compact attributes into
// parseBuilder using appendSerializedAttrsRoundTrip.
func writeSerializedAttrsRoundTrip(parseBuilder *strings.Builder, parseAttrs []HostAttr) bool {
	if parseBuilder == nil {
		return false
	}
	var scratch [256]byte
	buf, ok := appendSerializedAttrsRoundTrip(scratch[:0], parseAttrs)
	if !ok {
		return false
	}
	parseBuilder.Write(buf)
	return true
}

// isDeferredCommitHostFiber reports whether one null-dom placement fiber is a
// host that will materialize DOM during commit (deferred for the serialized
// mount attempt), so pre-commit walks like the append-batching count treat it
// as a DOM-bearing placement rather than a pass-through container.
func isDeferredCommitHostFiber(parseFiber *Fiber) bool {
	if parseFiber == nil || parseFiber.effectTag != effectTagPlacement || !IsDOMNodeNull(parseFiber.dom) {
		return false
	}
	parseTag, parseOk := parseFiber.typeOf.(string)
	return parseOk && parseTag != "FRAGMENT"
}

// isPassThroughComponentWrapper reports whether fiber is a DOM-less
// single-child wrapper (component or fragment) whose sole child can be
// serialized transparently as a direct DOM child of the enclosing parent.
func isPassThroughComponentWrapper(fiber *Fiber) bool {
	if fiber == nil || !IsDOMNodeNull(fiber.dom) || fiber.hydration != nil || fiber.fineGrained {
		return false
	}
	if fiber.child == nil || fiber.child.sibling != nil {
		return false
	}
	switch t := fiber.typeOf.(type) {
	case string:
		return t == "FRAGMENT"
	case *PortalElementType, *ReactiveTextElementType, *ReactiveRegionElementType,
		*ErrorBoundaryType, *AsyncBoundaryElementType:
		return false
	default:
		return true
	}
}

// unwrapSerializableMountFiber descends through pass-through single-child
// component/fragment wrappers to the underlying host placement fiber.
func unwrapSerializableMountFiber(fiber *Fiber) *Fiber {
	for fiber != nil {
		if _, isHost := fiber.typeOf.(string); isHost {
			if fiber.typeOf != "FRAGMENT" {
				return fiber
			}
		}
		if !isPassThroughComponentWrapper(fiber) {
			return nil
		}
		fiber = fiber.child
	}
	return nil
}

// tryCommitSerializedSubtree mounts one placement fiber's entire subtree from
// a single serialized HTML string when every node in it is a plain typed
// fast-lane host: one template parse plus a binding walk instead of one
// template parse per node. Returns false (with no side effects) when the
// adapter lacks the capability or any node is ineligible, in which case the
// caller uses the regular per-node path. On success the root fiber carries
// the mounted DOM (still to be appended and placement-processed by the
// caller) and every descendant is bound and cleared to effectTagNone.
func (parseRt *Runtime) tryCommitSerializedSubtree(parseFiber *Fiber) bool {
	if parseRt == nil || parseFiber == nil || parseFiber.child == nil {
		return false
	}
	parseSubtreeAdapter, parseOk := parseRt.domAdapter.(htmlSubtreeDOMAdapter)
	if !parseOk {
		return false
	}

	buf := parseRt.mountHTMLBuf[:0]
	var ok bool
	parseHostCount := 0
	buf, ok = serializeMountSubtreeBytes(parseFiber, buf, &parseHostCount)
	parseRt.mountHTMLBuf = buf
	if !ok || parseHostCount < serializedMountMinHosts {
		return false
	}

	parseRoot := parseSubtreeAdapter.CreateHTMLSubtree(string(buf))
	if IsDOMNodeNull(parseRoot) {
		return false
	}
	parseRt.bindSerializedSubtreeRoot(parseFiber, parseRoot)
	parseRt.profiling.serializedMountRoots++
	return true
}

// SerializedMountRoots reports how many placement roots (single subtrees or
// sibling-run members) mounted through the serialized-HTML strategy — the
// observable signal that the fast mount paths are actually firing.
func (parseRt *Runtime) SerializedMountRoots() int {
	if parseRt == nil {
		return 0
	}
	return parseRt.profiling.serializedMountRoots
}

// htmlFragmentDOMAdapter is the optional capability for parsing SEVERAL
// serialized sibling subtrees in one call; the returned node is a container
// (template content / mock fragment) whose children are the parsed roots.
type htmlFragmentDOMAdapter interface {
	CreateHTMLFragment(parseHTML string) DOMNode
}

// htmlFragmentAppendDOMAdapter can parse and append a serialized sibling run
// without round-tripping every root handle through Go.
type htmlFragmentAppendDOMAdapter interface {
	AppendHTMLFragment(parseParent DOMNode, parseHTML string) bool
}

// serializedChildBindDOMAdapter is the optional capability for binding a
// contiguous run of already-mounted child DOM nodes in one bridge call.
type serializedChildBindDOMAdapter interface {
	BindSerializedChildren(parseParent DOMNode, parseStartIndex int, parseCount int) []DOMNode
}

// tailRemoveDOMAdapter is the optional capability for removing a contiguous
// trailing run of direct DOM children (or clearing all children when count < 0)
// in a single bridge call without first binding those children into Go handles.
type tailRemoveDOMAdapter interface {
	RemoveTrailingChildren(parseParent DOMNode, parseCount int) bool
}

// prepareSerializedSiblingRuns pre-mounts maximal runs of consecutive
// eligible placement siblings from ONE combined HTML parse. Flat lists and
// component-wrapped lists (e.g. typed cards or hook cells) serialize into a
// pooled byte buffer. Both full-container mounts and pure trailing appends
// land directly through AppendHTMLFragment in two bridge calls with zero
// per-child GetNextSibling crossings.
func (parseRt *Runtime) prepareSerializedSiblingRuns(parseParent *Fiber, parseDomParent DOMNode) {
	if parseRt == nil || parseParent == nil || parseParent.child == nil {
		return
	}
	parseFragmentAdapter, parseOk := parseRt.domAdapter.(htmlFragmentDOMAdapter)
	if !parseOk {
		return
	}

	buf := parseRt.mountHTMLBuf[:0]
	parseRun := parseRt.mountRunScratch[:0]
	parseHostCount := 0
	// Direct AppendHTMLFragment is valid whenever the run reaches the tail of
	// parseParent.child, no child-order repair is pending, and no earlier
	// sibling still waits to be placed by commitWork (existing committed
	// siblings ahead of a trailing append are already in the DOM).
	hasPriorUnmountedPlacement := false
	canDirectAppendAtTail := !parseParent.needsChildOrder

	parseFlush := func(parseAtTail bool) {
		if len(parseRun) >= 2 && parseHostCount >= serializedMountMinHosts && len(buf) > 0 {
			if parseAtTail && canDirectAppendAtTail && !hasPriorUnmountedPlacement {
				if parseAppendAdapter, parseAppendOk := parseRt.domAdapter.(htmlFragmentAppendDOMAdapter); parseAppendOk &&
					!IsDOMNodeNull(parseDomParent) && parseAppendAdapter.AppendHTMLFragment(parseDomParent, string(buf)) {
					for _, parseMember := range parseRun {
						markSerializedRootUnbound(parseMember)
						for parseWrapper := parseMember.parent; parseWrapper != nil && parseWrapper != parseParent && IsDOMNodeNull(parseWrapper.dom); parseWrapper = parseWrapper.parent {
							parseWrapper.subtreeCommit = false
						}
						parseRt.profiling.serializedMountRoots++
					}
					buf = buf[:0]
					clear(parseRun)
					parseRun = parseRun[:0]
					parseHostCount = 0
					return
				}
			}
			parseFragment := parseFragmentAdapter.CreateHTMLFragment(string(buf))
			if !IsDOMNodeNull(parseFragment) {
				parseDomChild := parseRt.domAdapter.GetFirstChild(parseFragment)
				for _, parseMember := range parseRun {
					if IsDOMNodeNull(parseDomChild) {
						break
					}
					// Bind the member and its descendants; the member keeps
					// its placement tag so the commit walk appends it in
					// sibling order.
					parseRt.bindSerializedSubtreeRoot(parseMember, parseDomChild)
					parseMember.effectTag = effectTagPlacement
					parseRt.profiling.serializedMountRoots++
					parseDomChild = parseRt.domAdapter.GetNextSibling(parseDomChild)
				}
			}
		}
		buf = buf[:0]
		clear(parseRun)
		parseRun = parseRun[:0]
		parseHostCount = 0
	}

	for parseChild := parseParent.child; parseChild != nil; parseChild = parseChild.sibling {
		var parseTarget *Fiber
		if parseTag, isHost := parseChild.typeOf.(string); isHost && parseTag != "FRAGMENT" {
			if parseChild.effectTag == effectTagPlacement && IsDOMNodeNull(parseChild.dom) {
				parseTarget = parseChild
			}
		} else if parseChild.subtreeCommit || parseChild.effectTag == effectTagPlacement {
			parseCandidate := unwrapSerializableMountFiber(parseChild)
			if parseCandidate != nil && parseCandidate.effectTag == effectTagPlacement && IsDOMNodeNull(parseCandidate.dom) {
				parseTarget = parseCandidate
			}
		}
		if parseTarget != nil {
			parsePreLen := len(buf)
			parsePreHosts := parseHostCount
			var ok bool
			buf, ok = serializeMountSubtreeBytes(parseTarget, buf, &parseHostCount)
			if ok {
				parseRun = append(parseRun, parseTarget)
				continue
			}
			// O(1) rollback: simply reslice the byte buffer.
			buf = buf[:parsePreLen]
			parseHostCount = parsePreHosts
		}
		// Member ineligible (already committed sibling, or unserializable placement).
		if len(parseRun) > 0 {
			parseFlush(false)
			hasPriorUnmountedPlacement = true
		}
		if parseChild.effectTag == effectTagPlacement || isDeferredCommitHostFiber(parseChild) {
			hasPriorUnmountedPlacement = true
		}
	}
	parseFlush(true)
	parseRt.mountHTMLBuf = buf
	parseRt.mountRunScratch = parseRun
}

// markSerializedRootUnbound records that a directly appended serialized root
// and its descendants already exist in the DOM but do not yet have Go handles.
func markSerializedRootUnbound(parseFiber *Fiber) {
	if parseFiber == nil {
		return
	}
	parseFiber.dom = nil
	parseFiber.effectTag = effectTagNone
	parseFiber.subtreeCommit = false
	parseFiber.serializedUnbound = true
	markSerializedDescendantsUnbound(parseFiber)
}

func serializeMountSubtreeBytes(parseFiber *Fiber, buf []byte, parseHostCount *int) ([]byte, bool) {
	var ancestorStorage [16]string
	return serializeMountSubtreeWithinBytes(parseFiber, buf, parseHostCount, ancestorStorage[:0])
}

// serializeMountSubtreeWithinBytes carries the enclosing tags so a non-nesting
// tag can be refused when it appears inside itself. parseAncestors holds only
// tags inside the serialized subtree; it starts backed by a stack array.
func serializeMountSubtreeWithinBytes(parseFiber *Fiber, buf []byte, parseHostCount *int, parseAncestors []string) ([]byte, bool) {
	if parseFiber == nil {
		return buf, false
	}
	parseTag, parseOk := parseFiber.typeOf.(string)
	if !parseOk || parseTag == "TEXT_ELEMENT" || parseTag == "FRAGMENT" {
		return buf, false
	}
	parseLowerTag := parseTag
	if !isLowerASCIIAlphaNumDash(parseTag) {
		if !isSafeSerializedMountTag(parseTag) {
			return buf, false
		}
		parseLowerTag = strings.ToLower(parseTag)
	}
	if isSerializedMountSVGTag(parseLowerTag) {
		return buf, false
	}
	if isSerializedMountReshapedTag(parseLowerTag) {
		return buf, false
	}
	if isSerializedMountNonNestingTag(parseLowerTag) {
		for _, parseAncestor := range parseAncestors {
			if parseAncestor == parseLowerTag {
				return buf, false
			}
		}
	}
	if parseLowerTag == "p" && parseFiber.child != nil {
		for parseChild := parseFiber.child; parseChild != nil; parseChild = parseChild.sibling {
			if !isSerializableTextChild(parseChild) {
				return buf, false
			}
		}
	}
	if !isSerializableHostFiber(parseFiber) || parseFiber.fineGrained ||
		len(parseFiber.getEventCallbacks()) != 0 || !IsDOMNodeNull(parseFiber.dom) ||
		parseFiber.hydration != nil || parseFiber.effectTag != effectTagPlacement {
		return buf, false
	}
	buf = append(buf, '<')
	buf = append(buf, parseTag...)
	var ok bool
	buf, ok = appendSerializedAttrsRoundTrip(buf, parseFiber.getHostAttrs)
	if !ok {
		return buf, false
	}
	*parseHostCount++
	buf = append(buf, '>')
	if isVoidElement(parseLowerTag) {
		return buf, parseFiber.child == nil && !parseFiber.hasDirectText
	}
	if parseFiber.hasDirectText {
		if parseFiber.child != nil {
			return buf, false
		}
		buf = appendSerializedEscapedBytes(buf, parseFiber.textContent)
	} else {
		wasTextChild := false
		nextAncestors := append(parseAncestors, parseLowerTag)
		for parseChild := parseFiber.child; parseChild != nil; parseChild = parseChild.sibling {
			if isSerializableTextChild(parseChild) {
				parseText := serializableTextChildValue(parseChild)
				if parseText == "" || wasTextChild {
					return buf, false
				}
				buf = appendSerializedEscapedBytes(buf, parseText)
				wasTextChild = true
				continue
			}
			wasTextChild = false
			buf, ok = serializeMountSubtreeWithinBytes(parseChild, buf, parseHostCount, nextAncestors)
			if !ok {
				return buf, false
			}
		}
	}
	buf = append(buf, '<', '/')
	buf = append(buf, parseTag...)
	buf = append(buf, '>')
	return buf, true
}

// appendSerializedEscapedBytes appends Go html.EscapeString-compatible output
// directly onto buf using a 256-byte lookup table with zero per-byte switch
// overhead on safe ASCII/UTF-8 bytes.
func appendSerializedEscapedBytes(buf []byte, value string) []byte {
	start := 0
	for i := 0; i < len(value); i++ {
		if code := htmlEscapeTable[value[i]]; code != 0 {
			if i > start {
				buf = append(buf, value[start:i]...)
			}
			buf = append(buf, htmlEscapeStrings[code]...)
			start = i + 1
		}
	}
	if start == 0 {
		return append(buf, value...)
	}
	if start < len(value) {
		return append(buf, value[start:]...)
	}
	return buf
}

// writeSerializedEscapedString appends Go html.EscapeString-compatible output
// directly to builder using the 256-byte lookup table.
func writeSerializedEscapedString(builder *strings.Builder, value string) {
	start := 0
	for i := 0; i < len(value); i++ {
		if code := htmlEscapeTable[value[i]]; code != 0 {
			if i > start {
				builder.WriteString(value[start:i])
			}
			builder.WriteString(htmlEscapeStrings[code])
			start = i + 1
		}
	}
	if start == 0 {
		builder.WriteString(value)
		return
	}
	if start < len(value) {
		builder.WriteString(value[start:])
	}
}

// isSafeSerializedMountTag reports whether one tag name can round-trip through
// a serialized HTML parse without escaping (letters, digits, hyphen).
func isSafeSerializedMountTag(parseTag string) bool {
	if parseTag == "" {
		return false
	}
	for parseIndex := 0; parseIndex < len(parseTag); parseIndex++ {
		parseC := parseTag[parseIndex]
		switch {
		case parseC >= 'a' && parseC <= 'z':
		case parseC >= 'A' && parseC <= 'Z':
		case parseC >= '0' && parseC <= '9':
		case parseC == '-':
		default:
			return false
		}
	}
	return true
}

// isSerializableTextChild reports whether one child fiber is a plain
// mounted-from-scratch text node the serializer may inline.
func isSerializableTextChild(parseFiber *Fiber) bool {
	if parseFiber == nil || parseFiber.effectTag != effectTagPlacement ||
		!IsDOMNodeNull(parseFiber.dom) || parseFiber.hydration != nil || parseFiber.child != nil {
		return false
	}
	parseTag, parseOk := parseFiber.typeOf.(string)
	return parseOk && parseTag == "TEXT_ELEMENT"
}

// serializableTextChildValue mirrors createDom's TEXT_ELEMENT value lookup.
func serializableTextChildValue(parseFiber *Fiber) string {
	parseText := parseFiber.textContent
	if parseText == "" && parseFiber.props != nil {
		parseText, _ = parseFiber.props["nodeValue"].(string)
	}
	return parseText
}

// bindSerializedSubtreeRoot installs the parsed root handle and marks its
// descendants as already materialized but not yet bound into Go. The previous
// implementation eagerly zipped every descendant using GetFirstChild plus
// GetNextSibling, paying roughly two Go/JS crossings per node during mount.
// Reconciliation only needs those handles when a parent is subsequently
// visited, so bindSerializedChildLevel resolves them one level at a time.
func (parseRt *Runtime) bindSerializedSubtreeRoot(parseFiber *Fiber, parseDom DOMNode) {
	parseFiber.dom = parseDom
	parseFiber.subtreeCommit = false
	parseFiber.serializedUnbound = false
	for parseChild := parseFiber.child; parseChild != nil; parseChild = parseChild.sibling {
		markSerializedSubtreeChildUnbound(parseChild)
	}
}

func markSerializedSubtreeChildUnbound(parseFiber *Fiber) {
	if parseFiber == nil {
		return
	}
	parseFiber.subtreeCommit = false
	if _, isHost := parseFiber.typeOf.(string); isHost && parseFiber.typeOf != "FRAGMENT" {
		parseFiber.effectTag = effectTagNone
		parseFiber.serializedUnbound = true
		markSerializedDescendantsUnbound(parseFiber)
		return
	}
	// Pass-through component/fragment wrapper: keep wrapper dom nil, clear
	// placement tag if needed, and mark its inner host child unbound.
	for parseChild := parseFiber.child; parseChild != nil; parseChild = parseChild.sibling {
		markSerializedSubtreeChildUnbound(parseChild)
	}
}

func markSerializedDescendantsUnbound(parseFiber *Fiber) {
	for parseChild := parseFiber.child; parseChild != nil; parseChild = parseChild.sibling {
		markSerializedSubtreeChildUnbound(parseChild)
	}
}

// unwrapBoundTarget resolves one direct child fiber (either a host/text fiber
// or a single-child pass-through component/fragment wrapper) to its DOM-bearing
// host fiber for serialized child-level binding.
func unwrapBoundTarget(fiber *Fiber) *Fiber {
	for fiber != nil {
		if t, isHost := fiber.typeOf.(string); isHost && t != "FRAGMENT" {
			return fiber
		}
		if fiber.child == nil || fiber.child.sibling != nil {
			return nil
		}
		fiber = fiber.child
	}
	return nil
}

// syncBoundTargetFromAlternate copies an already-bound DOM handle from a
// fiber's alternate onto the work-in-progress target so commit-time lazy
// binding stays synchronized with deletions that bound the old parent first.
func syncBoundTargetFromAlternate(parseFiber *Fiber) {
	parseTarget := unwrapBoundTarget(parseFiber)
	if parseTarget != nil && parseTarget.serializedUnbound &&
		parseTarget.alternate != nil && !IsDOMNodeNull(parseTarget.alternate.dom) {
		parseTarget.dom = parseTarget.alternate.dom
		parseTarget.serializedUnbound = false
	}
}

// ensureCommittedFiberDOMBound ensures one committed (old-tree) host fiber and
// any unbound host ancestors above it have live DOM handles before deletions or
// child-order repairs touch its children.
func (parseRt *Runtime) ensureCommittedFiberDOMBound(parseFiber *Fiber) {
	if parseRt == nil || parseFiber == nil {
		return
	}
	if !IsDOMNodeNull(parseFiber.dom) && !parseFiber.serializedUnbound {
		return
	}
	var chainBuf [32]*Fiber
	chain := chainBuf[:0]
	parseCur := parseFiber
	for parseCur != nil {
		if !IsDOMNodeNull(parseCur.dom) && !parseCur.serializedUnbound {
			break
		}
		if parseTag, isHost := parseCur.typeOf.(string); isHost && parseTag != "FRAGMENT" && parseCur.serializedUnbound {
			chain = append(chain, parseCur)
		}
		parseCur = parseCur.parent
	}
	if parseCur == nil || IsDOMNodeNull(parseCur.dom) {
		return
	}
	parseRt.bindSerializedChildLevel(parseCur)
	for i := len(chain) - 1; i >= 0; i-- {
		parseAncestor := chain[i]
		if !IsDOMNodeNull(parseAncestor.dom) {
			parseRt.bindSerializedChildLevel(parseAncestor)
		}
	}
}

// hasAnyUnboundDirectChild reports whether parseParent has at least one direct
// child (or single-child wrapper target) still marked serializedUnbound.
func hasAnyUnboundDirectChild(parseParent *Fiber) bool {
	if parseParent == nil {
		return false
	}
	for parseChild := parseParent.child; parseChild != nil; parseChild = parseChild.sibling {
		if parseTarget := unwrapBoundTarget(parseChild); parseTarget != nil && parseTarget.serializedUnbound {
			return true
		}
	}
	return false
}

// commitDeletionsBatch processes parseRt.deletions in commitRoot. Contiguous
// trailing runs of unbound serialized siblings remove directly in JS via
// RemoveTrailingChildren with zero per-node binding or handle allocation; any
// remaining deletions bind their old host parent level first so every deleted
// node and surviving sibling gets its handle while the old DOM order is intact.
func (parseRt *Runtime) commitDeletionsBatch() {
	parseCount := len(parseRt.deletions)
	if parseCount == 0 {
		return
	}
	parseTailAdapter, hasTailAdapter := parseRt.domAdapter.(tailRemoveDOMAdapter)
	parseHandled := false
	for i := 0; i < parseCount; {
		parseFirst := parseRt.deletions[i]
		if parseFirst == nil {
			i++
			continue
		}
		if hasTailAdapter && parseFirst.parent != nil {
			parseOldParent := parseFirst.parent
			parseParentTag, isHostParent := parseOldParent.typeOf.(string)
			if isHostParent && parseParentTag != "FRAGMENT" &&
				(!IsDOMNodeNull(parseOldParent.dom) || parseOldParent.serializedUnbound) {
				parseFirstTarget := unwrapBoundTarget(parseFirst)
				if parseFirstTarget != nil && parseFirstTarget.serializedUnbound {
					// Measure maximal contiguous sibling run under parseOldParent.
					j := i
					for j+1 < parseCount {
						parseNext := parseRt.deletions[j+1]
						if parseNext == nil || parseNext.parent != parseOldParent || parseRt.deletions[j].sibling != parseNext {
							break
						}
						parseNextTarget := unwrapBoundTarget(parseNext)
						if parseNextTarget == nil || !parseNextTarget.serializedUnbound {
							break
						}
						j++
					}
					// Valid tail removal iff the contiguous run reaches the tail of parseOldParent.child.
					if parseRt.deletions[j].sibling == nil {
						parseRt.ensureCommittedFiberDOMBound(parseOldParent)
						if !IsDOMNodeNull(parseOldParent.dom) {
							parseRemoveCount := j - i + 1
							if parseFirst == parseOldParent.child {
								parseRemoveCount = -1 // full clear via parent.textContent = ""
							}
							for k := i; k <= j; k++ {
								parseDel := parseRt.deletions[k]
								parseRt.runCleanups(parseDel)
								parseRt.teardownDeletedSubtree(parseDel)
							}
							if parseTailAdapter.RemoveTrailingChildren(parseOldParent.dom, parseRemoveCount) {
								for k := i; k <= j; k++ {
									parseRt.releaseDeletedSubtree(parseRt.deletions[k])
									parseRt.deletions[k] = nil
								}
								parseHandled = true
								i = j + 1
								continue
							}
						}
					}
				}
			}
		}
		i++
	}
	// Pre-bind any remaining deletion whose parent still has unbound serialized
	// children, while all non-tail children are still in their old DOM order.
	for _, parseFiber := range parseRt.deletions {
		if parseFiber == nil {
			continue
		}
		parseHostParent := parseFiber.parent
		for parseHostParent != nil {
			if parseTag, isHost := parseHostParent.typeOf.(string); isHost && parseTag != "FRAGMENT" {
				break
			}
			parseHostParent = parseHostParent.parent
		}
		if parseHostParent != nil && (parseHostParent.serializedUnbound || hasAnyUnboundDirectChild(parseHostParent)) {
			parseRt.ensureCommittedFiberDOMBound(parseHostParent)
			parseRt.bindSerializedChildLevel(parseHostParent)
		}
	}
	for _, parseFiber := range parseRt.deletions {
		if parseFiber == nil {
			continue
		}
		parseRt.commitWork(parseFiber, nil)
	}
	_ = parseHandled
}

// bindNeededSerializedChildren resolves only the direct unbound children of
// parseWipParent that will actually be touched during this commit (updated,
// descended into, or reordered), leaving untouched rows and pure trailing
// appends unbound with zero bridge calls.
func (parseRt *Runtime) bindNeededSerializedChildren(parseWipParent *Fiber) {
	if parseRt == nil || parseWipParent == nil || parseWipParent.alternate == nil ||
		parseWipParent.child == nil || IsDOMNodeNull(parseWipParent.dom) {
		return
	}
	if parseWipParent.needsChildOrder {
		// Reorders and mid-list insertions require every existing child's DOM
		// handle in the OLD committed order before applyCommittedChildOrder.
		if hasAnyUnboundDirectChild(parseWipParent.alternate) {
			parseRt.bindSerializedChildLevel(parseWipParent.alternate)
		}
		for parseChild := parseWipParent.child; parseChild != nil; parseChild = parseChild.sibling {
			syncBoundTargetFromAlternate(parseChild)
		}
		return
	}

	firstNeed := -1
	lastNeed := -1
	domIdx := 0
	canUseRangeIndex := true
	for parseChild := parseWipParent.child; parseChild != nil; parseChild = parseChild.sibling {
		if parseChild.effectTag == effectTagPlacement {
			continue
		}
		parseTarget := unwrapBoundTarget(parseChild)
		if parseTarget == nil {
			canUseRangeIndex = false
			domIdx++
			continue
		}
		if parseTarget.serializedUnbound {
			if parseTarget.alternate != nil && !IsDOMNodeNull(parseTarget.alternate.dom) {
				parseTarget.dom = parseTarget.alternate.dom
				parseTarget.serializedUnbound = false
			} else if parseChild.effectTag != effectTagNone || parseChild.subtreeCommit ||
				parseChild.needsChildOrder || parseChild.portalUnresolved ||
				(parseTarget != parseChild && (parseTarget.effectTag != effectTagNone ||
					parseTarget.subtreeCommit || parseTarget.needsChildOrder || parseTarget.portalUnresolved)) {
				if firstNeed < 0 {
					firstNeed = domIdx
				}
				lastNeed = domIdx
			}
		}
		domIdx++
	}
	if firstNeed < 0 {
		return
	}
	if !canUseRangeIndex {
		parseRt.bindSerializedChildLevel(parseWipParent.alternate)
		for parseChild := parseWipParent.child; parseChild != nil; parseChild = parseChild.sibling {
			syncBoundTargetFromAlternate(parseChild)
		}
		return
	}
	if parseBatchBinder, parseOk := parseRt.domAdapter.(serializedChildBindDOMAdapter); parseOk {
		parseCount := lastNeed - firstNeed + 1
		parseBoundNodes := parseBatchBinder.BindSerializedChildren(parseWipParent.dom, firstNeed, parseCount)
		if len(parseBoundNodes) > 0 {
			parseIdx := 0
			parseBoundIdx := 0
			for parseChild := parseWipParent.child; parseChild != nil && parseBoundIdx < len(parseBoundNodes); parseChild = parseChild.sibling {
				if parseChild.effectTag == effectTagPlacement {
					continue
				}
				if parseIdx >= firstNeed {
					parseTarget := unwrapBoundTarget(parseChild)
					if parseTarget != nil && parseTarget.serializedUnbound {
						parseTarget.dom = parseBoundNodes[parseBoundIdx]
						parseTarget.serializedUnbound = false
						if parseTarget.alternate != nil {
							parseTarget.alternate.dom = parseBoundNodes[parseBoundIdx]
							parseTarget.alternate.serializedUnbound = false
						}
					}
					parseBoundIdx++
				}
				parseIdx++
			}
			return
		}
	}
	// Fallback for adapters without BindSerializedChildren (e.g. mockdom).
	parseDomChild := parseRt.domAdapter.GetFirstChild(parseWipParent.dom)
	for parseChild := parseWipParent.child; parseChild != nil && !IsDOMNodeNull(parseDomChild); parseChild = parseChild.sibling {
		if parseChild.effectTag == effectTagPlacement {
			continue
		}
		parseTarget := unwrapBoundTarget(parseChild)
		if parseTarget != nil && parseTarget.serializedUnbound {
			parseTarget.dom = parseDomChild
			parseTarget.serializedUnbound = false
			if parseTarget.alternate != nil {
				parseTarget.alternate.dom = parseDomChild
				parseTarget.alternate.serializedUnbound = false
			}
		}
		parseDomChild = parseRt.domAdapter.GetNextSibling(parseDomChild)
	}
}

// bindSerializedChildLevel resolves one already-parsed direct child list while
// its committed sibling order is still authoritative. It intentionally does
// not descend; untouched subtrees retain the mount-time bridge savings. When
// the adapter supports BindSerializedChildren, all unbound children from the
// first unbound index onward bind in a single bridge call.
func (parseRt *Runtime) bindSerializedChildLevel(parseParent *Fiber) {
	if parseRt == nil || parseParent == nil || parseParent.child == nil || IsDOMNodeNull(parseParent.dom) {
		return
	}
	firstUnboundIdx := -1
	totalChildren := 0
	canUseIndex := true
	for parseChild := parseParent.child; parseChild != nil; parseChild = parseChild.sibling {
		parseTarget := unwrapBoundTarget(parseChild)
		if parseTarget == nil {
			canUseIndex = false
		}
		if parseTarget != nil && parseTarget.serializedUnbound && firstUnboundIdx < 0 {
			firstUnboundIdx = totalChildren
		}
		totalChildren++
	}
	if firstUnboundIdx < 0 {
		return
	}
	if canUseIndex {
		if parseBatchBinder, parseOk := parseRt.domAdapter.(serializedChildBindDOMAdapter); parseOk {
			parseCount := totalChildren - firstUnboundIdx
			parseBoundNodes := parseBatchBinder.BindSerializedChildren(parseParent.dom, firstUnboundIdx, parseCount)
			if len(parseBoundNodes) > 0 {
				parseIdx := 0
				parseBoundIdx := 0
				for parseChild := parseParent.child; parseChild != nil && parseBoundIdx < len(parseBoundNodes); parseChild = parseChild.sibling {
					if parseIdx >= firstUnboundIdx {
						parseTarget := unwrapBoundTarget(parseChild)
						if parseTarget != nil && parseTarget.serializedUnbound {
							parseTarget.dom = parseBoundNodes[parseBoundIdx]
							parseTarget.serializedUnbound = false
						}
						parseBoundIdx++
					}
					parseIdx++
				}
				return
			}
		}
	}
	parseDomChild := parseRt.domAdapter.GetFirstChild(parseParent.dom)
	for parseChild := parseParent.child; parseChild != nil && !IsDOMNodeNull(parseDomChild); parseChild = parseChild.sibling {
		parseTarget := unwrapBoundTarget(parseChild)
		if parseTarget != nil && parseTarget.serializedUnbound {
			parseTarget.dom = parseDomChild
			parseTarget.serializedUnbound = false
		}
		parseDomChild = parseRt.domAdapter.GetNextSibling(parseDomChild)
	}
}
