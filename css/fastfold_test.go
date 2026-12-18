package css

import (
	"hash/fnv"
	"strconv"
	"testing"
)

// The fast fold path must be indistinguishable from the slow one. These tests are
// written against observable behaviour (the class New returns, and the CSS that
// gets registered) rather than against foldCache internals, so they keep meaning
// if the caching strategy changes again.

// A fold key is only allowed to be reused when the rules genuinely produce the
// same CSS. The dangerous direction is a FALSE HIT: two different rule-sets
// digesting the same and the second caller receiving the first one's class.
func TestFastFoldDoesNotCollideAcrossDifferentRuleSets(parseT *testing.T) {
	resetFastFoldTest()

	parseCases := []struct {
		name  string
		rules []Rule
	}{
		{"color red", []Rule{TextColor(Hex("#ff0000"))}},
		{"color blue", []Rule{TextColor(Hex("#0000ff"))}},
		{"bg red", []Rule{Bg(Hex("#ff0000"))}},
		{"two decls", []Rule{TextColor(Hex("#ff0000")), Bg(Hex("#0000ff"))}},
		{"same decls, other order", []Rule{Bg(Hex("#0000ff")), TextColor(Hex("#ff0000"))}},
		{"padding 4", []Rule{Padding(Px(4))}},
		{"padding 40", []Rule{Padding(Px(40))}},
		{"empty", []Rule{}},
	}

	parseSeen := map[string]string{}
	for _, parseCase := range parseCases {
		parseClass := string(New(parseCase.rules...))
		if parseClass == "" {
			continue
		}
		// Two cases may legitimately share a class only if their CSS is identical —
		// which is true for the two orderings of non-conflicting declarations.
		if parseOther, parseDup := parseSeen[parseClass]; parseDup {
			parseBothOrderings := parseCase.name == "same decls, other order" && parseOther == "two decls"
			if !parseBothOrderings {
				parseT.Fatalf("distinct rule-sets %q and %q folded to the same class %q",
					parseOther, parseCase.name, parseClass)
			}
			continue
		}
		parseSeen[parseClass] = parseCase.name
	}
}

// This is the case an order-INDEPENDENT digest gets wrong, and the reason
// fastfold.go digests in order.
//
// canonicalize resolves a conflict by argument order (later wins), so these two
// folds must produce different classes. A sum/xor digest would key them
// identically and hand the second caller the first one's colour.
func TestFastFoldRespectsConflictOrdering(parseT *testing.T) {
	resetFastFoldTest()

	parseRedThenBlue := string(New(TextColor(Hex("#ff0000")), TextColor(Hex("#0000ff"))))
	parseBlueThenRed := string(New(TextColor(Hex("#0000ff")), TextColor(Hex("#ff0000"))))

	if parseRedThenBlue == "" || parseBlueThenRed == "" {
		parseT.Fatal("expected both conflicting folds to produce classes")
	}
	if parseRedThenBlue == parseBlueThenRed {
		parseT.Fatalf("conflicting declarations must fold by argument order, but both orders gave %q — "+
			"the fold digest has become order-independent", parseRedThenBlue)
	}

	parseSheet := getFastFoldStyleBlock()
	if !contains(parseSheet, "#0000ff") || !contains(parseSheet, "#ff0000") {
		parseT.Fatalf("both winning colours should be registered; got %q", parseSheet)
	}
}

// A repeat fold must return the identical class, and must not register a second
// copy of the CSS. This is the property the cache exists for.
func TestFastFoldRepeatIsStableAndEmitsOnce(parseT *testing.T) {
	resetFastFoldTest()

	parseRules := func() []Rule {
		// Rebuilt every call on purpose: a render loop constructs fresh Rule values
		// each pass, so the cache must key on CONTENT, not on identity.
		return []Rule{TextColor(Hex("#123456")), Padding(Px(8)), Gap(Px(4))}
	}

	parseFirst := string(New(parseRules()...))
	if parseFirst == "" {
		parseT.Fatal("expected a class")
	}
	parseBlockAfterFirst := getFastFoldStyleBlock()
	if !contains(parseBlockAfterFirst, "#123456") {
		parseT.Fatalf("first fold returned a class without emitting its CSS: %q", parseBlockAfterFirst)
	}

	for i := range 25 {
		if parseRepeat := string(New(parseRules()...)); parseRepeat != parseFirst {
			parseT.Fatalf("repeat fold %d returned %q, want %q", i, parseRepeat, parseFirst)
		}
	}
	if parseBlockAfter := getFastFoldStyleBlock(); parseBlockAfter != parseBlockAfterFirst {
		parseT.Fatalf("repeat folds re-emitted CSS.\n before: %q\n  after: %q",
			parseBlockAfterFirst, parseBlockAfter)
	}
}

// Reset must clear the fold cache with everything else. A surviving entry hands
// back a class whose CSS is no longer registered — markup that still carries the
// class name but has lost its styling.
func TestFastFoldIsClearedByReset(parseT *testing.T) {
	resetFastFoldTest()
	parseClass := string(New(TextColor(Hex("#abcdef"))))
	if parseClass == "" {
		parseT.Fatal("expected a class")
	}
	if !contains(getFastFoldStyleBlock(), "#abcdef") {
		parseT.Fatal("expected the colour to be registered before Reset")
	}

	resetFastFoldTest()
	if parseBlock := getFastFoldStyleBlock(); contains(parseBlock, "#abcdef") {
		parseT.Fatalf("Reset should have dropped the registered CSS; got %q", parseBlock)
	}
	// Folding the same rules again must re-register the CSS rather than returning a
	// cached class with nothing behind it.
	if parseAgain := string(New(TextColor(Hex("#abcdef")))); parseAgain != parseClass {
		parseT.Fatalf("post-Reset fold returned %q, want the same content-hashed class %q", parseAgain, parseClass)
	}
	if !contains(getFastFoldStyleBlock(), "#abcdef") {
		parseT.Fatal("post-Reset fold returned a class but did not re-emit its CSS")
	}
}

func contains(parseHaystack, parseNeedle string) bool {
	return len(parseNeedle) == 0 || indexOf(parseHaystack, parseNeedle) >= 0
}

func indexOf(parseHaystack, parseNeedle string) int {
	for i := 0; i+len(parseNeedle) <= len(parseHaystack); i++ {
		if parseHaystack[i:i+len(parseNeedle)] == parseNeedle {
			return i
		}
	}
	return -1
}

// TestMultiDeclConstructorsPrecomputeDeclHashAndFoldIdentically verifies that
// every multi-declaration constructor and Keyframes precomputes a non-zero
// declHash matching hashDecls/hashSingleDecl and produces identical fold keys
// and emitted CSS output compared to the unhashed fallback path.
func TestMultiDeclConstructorsPrecomputeDeclHashAndFoldIdentically(t *testing.T) {
	cases := []struct {
		name  string
		build func() Rule
	}{
		{"PaddingX", func() Rule { return PaddingX(Px(8)) }},
		{"PaddingY", func() Rule { return PaddingY(Px(12)) }},
		{"MarginX", func() Rule { return MarginX(Px(4)) }},
		{"MarginY", func() Rule { return MarginY(Px(6)) }},
		{"InsetX", func() Rule { return InsetX(Zero) }},
		{"InsetY", func() Rule { return InsetY(Px(2)) }},
		{"BorderX", func() Rule { return BorderX(Px(1), Slate200) }},
		{"BorderY", func() Rule { return BorderY(Px(2), Black) }},
		{"RoundedTop", func() Rule { return RoundedTop(Px(4)) }},
		{"RoundedBottom", func() Rule { return RoundedBottom(Px(6)) }},
		{"RoundedLeft", func() Rule { return RoundedLeft(Px(8)) }},
		{"RoundedRight", func() Rule { return RoundedRight(Px(10)) }},
		{"BgClip.Text", func() Rule { return BgClip.Text }},
		{"MaskImage", func() Rule {
			return MaskImage(LinearGradientTo(ToBottom, Stop(Black), Stop(Transparent)))
		}},
		{"MaskSize", func() Rule { return MaskSize(BgCover) }},
		{"MaskRepeat.Repeat", func() Rule { return MaskRepeat.Repeat }},
		{"MaskRepeat.NoRepeat", func() Rule { return MaskRepeat.NoRepeat }},
		{"MaskRepeat.RepeatX", func() Rule { return MaskRepeat.RepeatX }},
		{"MaskRepeat.RepeatY", func() Rule { return MaskRepeat.RepeatY }},
		{"TextOverflowEllipsis", func() Rule { return TextOverflowEllipsis() }},
		{"TransitionLonghands", func() Rule { return TransitionLonghands(PropColors, Ms(120), Ease) }},
		{"Keyframes", func() Rule {
			return Keyframes("spin",
				At("from", Raw("transform", "rotate(0deg)")),
				At("to", Raw("transform", "rotate(360deg)")),
			)
		}},
		{"Animation", func() Rule { return Animation(Ms(200), Linear) }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r1 := tc.build()
			r2 := tc.build()
			if r1.declHash == 0 {
				t.Fatalf("%s: expected non-zero declHash", tc.name)
			}
			if r1.hasSingle && len(r1.decls) == 0 {
				wantHash := hashSingleDecl(r1.single.property, r1.single.value)
				if r1.declHash != wantHash {
					t.Fatalf("%s: declHash = %d, want hashSingleDecl = %d", tc.name, r1.declHash, wantHash)
				}
				if gotSliceHash := hashDecls([]declaration{r1.single}); gotSliceHash != r1.declHash {
					t.Fatalf("%s: hashDecls(single) = %d, want %d", tc.name, gotSliceHash, r1.declHash)
				}
			} else {
				wantHash := hashDecls(r1.decls)
				if r1.declHash != wantHash {
					t.Fatalf("%s: declHash = %d, want hashDecls = %d", tc.name, r1.declHash, wantHash)
				}
			}

			if k1, k2 := computeFoldKey([]Rule{r1}), computeFoldKey([]Rule{r2}); k1 != k2 {
				t.Fatalf("%s: fold keys differed across identical constructions: %+v vs %+v", tc.name, k1, k2)
			}

			h1 := Hover(r1)
			h2 := Hover(r2)
			if h1[0].declHash != r1.declHash {
				t.Fatalf("%s: variant stripped declHash: got %d, want %d", tc.name, h1[0].declHash, r1.declHash)
			}
			if hk1, hk2 := computeFoldKey(h1), computeFoldKey(h2); hk1 != hk2 {
				t.Fatalf("%s: variant fold keys differed: %+v vs %+v", tc.name, hk1, hk2)
			}

			imp := MarkImportant(r1)
			if imp.declHash == 0 {
				t.Fatalf("%s: MarkImportant produced zero declHash", tc.name)
			}

			// Verify identical class and CSS output against a copy forced onto the slow path.
			rSlow := r1
			rSlow.declHash = 0

			resetFastFoldTest()
			fastClass := New(r1)
			fastCSS := getFastFoldStyleBlock()

			resetFastFoldTest()
			slowClass := New(rSlow)
			slowCSS := getFastFoldStyleBlock()

			if fastClass == "" {
				t.Fatalf("%s: New returned empty class", tc.name)
			}
			if fastClass != slowClass {
				t.Fatalf("%s: class mismatch fast=%q slow=%q", tc.name, fastClass, slowClass)
			}
			if fastCSS != slowCSS {
				t.Fatalf("%s: CSS mismatch\nfast: %q\nslow: %q", tc.name, fastCSS, slowCSS)
			}
		})
	}
}

// TestShortHashAndFingerprintMatchStdlibFNV64a verifies that the zero-alloc
// inline FNV-1a functions in registry.go produce bit-for-bit identical results
// to hash/fnv.New64a().
func TestShortHashAndFingerprintMatchStdlibFNV64a(t *testing.T) {
	inputs := []string{
		"",
		"a",
		"color:red;",
		"padding-left:8px;padding-right:8px;",
		"content:'★—🚀';",
		"\x00abc\x00def",
		".c-abc{display:flex;gap:8px;}@media (min-width:768px){.c-abc:hover{background-color:#0f172a;}}",
	}
	for _, s := range inputs {
		h := fnv.New64a()
		_, _ = h.Write([]byte(s))
		wantSum := h.Sum64()
		wantShort := strconv.FormatUint(wantSum, 36)

		if gotSum := cssContentFingerprint(s); gotSum != wantSum {
			t.Fatalf("cssContentFingerprint(%q) = %#x, want %#x", s, gotSum, wantSum)
		}
		if gotShort := shortHash(s); gotShort != wantShort {
			t.Fatalf("shortHash(%q) = %q, want %q", s, gotShort, wantShort)
		}
	}

	allocs := testing.AllocsPerRun(100, func() {
		_ = cssContentFingerprint("padding-left:8px;padding-right:8px;")
	})
	if allocs != 0 {
		t.Fatalf("cssContentFingerprint allocated %.1f times, want 0", allocs)
	}
}

// TestApplyVariantSelectorAndAtRulesComposition pins selector substitution
// when inner selectorTemplate is empty vs non-empty and verifies atRules slices
// are not aliased across sibling variant wrappings.
func TestApplyVariantSelectorAndAtRulesComposition(t *testing.T) {
	base := PaddingX(Px(8))
	hovered := Hover(base)
	if len(hovered) != 1 || hovered[0].scope.selectorTemplate != "&:hover" {
		t.Fatalf("Hover selectorTemplate = %+v, want &:hover", hovered)
	}

	nested := Descendant(El("h3"), hovered...)
	if len(nested) != 1 || nested[0].scope.selectorTemplate != "& h3:hover" {
		t.Fatalf("nested selectorTemplate = %+v, want & h3:hover", nested)
	}

	innerMedia := Media(MinW(640), hovered...)
	outerA := Media(Dark, innerMedia...)
	outerB := Media(ReducedMotion, innerMedia...)

	if len(innerMedia[0].scope.atRules) != 1 {
		t.Fatalf("innerMedia atRules mutated: %v", innerMedia[0].scope.atRules)
	}
	if len(outerA[0].scope.atRules) != 2 || outerA[0].scope.atRules[1] != "@media "+string(Dark) {
		t.Fatalf("outerA atRules = %v", outerA[0].scope.atRules)
	}
	if len(outerB[0].scope.atRules) != 2 || outerB[0].scope.atRules[1] != "@media "+string(ReducedMotion) {
		t.Fatalf("outerB atRules = %v", outerB[0].scope.atRules)
	}
}
