package validate

import "testing"

func TestUUID_CanonicalizesEverySpelling(t *testing.T) {
	const want = "0f8fad5b-d9cb-469f-a165-70867728950e"
	for _, in := range []string{
		want,
		"0F8FAD5B-D9CB-469F-A165-70867728950E",
		"{0f8fad5b-d9cb-469f-a165-70867728950e}",
		"urn:uuid:0f8fad5b-d9cb-469f-a165-70867728950e",
		"0f8fad5bd9cb469fa16570867728950e",
	} {
		got, ok := UUID(in)
		if !ok || got != want {
			t.Errorf("UUID(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	if _, ok := UUID("not-a-uuid"); ok {
		t.Error("accepted an invalid UUID")
	}
}

func TestText(t *testing.T) {
	for in, want := range map[string]bool{
		"สมชาย":          true,
		"line\nbreak":    true,
		"nul\x00byte":    false,
		"bad \xff utf-8": false,
		"":               true,
	} {
		if got := Text(in); got != want {
			t.Errorf("Text(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestLenCountsCharacters(t *testing.T) {
	if n := Len("ผัดกะเพรา"); n != 9 {
		t.Errorf("Len = %d, want 9 characters (27 bytes)", n)
	}
	if !TextBetween("ข้าวมันไก่", 1, 10) {
		t.Error("10-character Thai name rejected by a 10-character limit")
	}
}
