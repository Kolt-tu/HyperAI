package cache

import "testing"

func TestNormalizeAndBuildKey(t *testing.T) {
	k1 := BuildKey("  用C语言写一个红黑树？ ")
	k2 := BuildKey("用c语言写一个红黑树")
	if k1 != k2 {
		t.Fatalf("expected normalized keys to match: %q != %q", k1, k2)
	}
}

func TestIsSemanticCandidateCompatible(t *testing.T) {
	if IsSemanticCandidateCompatible("用c语言写一个红黑树", "用python写一个红黑树") {
		t.Error("expected language conflict between C and Python")
	}
	if IsSemanticCandidateCompatible("用c++写红黑树", "用c语言写红黑树") {
		t.Error("expected language conflict between C++ and C")
	}
	if !IsSemanticCandidateCompatible("用c语言写一个红黑树", "用C语言实现rbtree") {
		t.Error("expected same-language standalone queries to be compatible")
	}
	q1 := "用c语言写一个红黑树" + ContextualQuerySep + "把它改成c++版本"
	q2 := "给我写个c语言的红黑树" + ContextualQuerySep + "换成C++实现"
	q3 := "给我写个c语言的红黑树" + ContextualQuerySep + "换成Java实现"
	if !IsSemanticCandidateCompatible(q1, q2) {
		t.Error("expected matching contextual follow-ups to be compatible")
	}
	if IsSemanticCandidateCompatible(q1, q3) {
		t.Error("expected C++ vs Java contextual follow-ups to conflict")
	}
	if IsSemanticCandidateCompatible(q1, "用c语言写一个红黑树") {
		t.Error("expected contextual follow-up not to match standalone question")
	}
}
