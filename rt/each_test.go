package rt

import "testing"

func TestEachKey(t *testing.T) {
	const str, num = "Std.Prelude.String", "Std.Prelude.Int"
	device := FieldsKey("Main.Device", "digest", str, "since", num)
	if got := TypeKey(device); got != "Main.Device" {
		t.Errorf("the type is %q", got)
	}
	each := EachKey("Std.Prelude.Option", device)
	if got, want := TypeKey(each), "{digest:Std.Prelude.Option("+str+"),since:Std.Prelude.Option("+num+"),}"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := TypeKey(EachKey("F", each)), "{digest:F(Std.Prelude.Option("+str+")),since:F(Std.Prelude.Option("+num+")),}"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := TypeKey(EachKey("F", "?a")); got != "Each(F,?a)" {
		t.Errorf("an unknown type gives %q", got)
	}
}
