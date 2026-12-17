package jsonx

import "testing"

func TestRoundTripKeepsOrder(t *testing.T) {
	in := `{
  "zeta": 1,
  "alpha": {
    "b": [
      true,
      null,
      "x<y"
    ],
    "a": 2.50
  },
  "empty": {},
  "list": []
}
`
	v, err := Parse([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	out, err := Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != in {
		t.Fatalf("round trip changed the document:\n%s", out)
	}
}

func TestEdit(t *testing.T) {
	v, _ := Parse([]byte(`{"b":1,"a":2}`))
	o := v.(*Object)
	o.Set("c", 3)
	o.Delete("b")
	child, err := o.Child("d")
	if err != nil {
		t.Fatal(err)
	}
	child.Set("x", "y")
	out, _ := Marshal(o)
	want := "{\n  \"a\": 2,\n  \"c\": 3,\n  \"d\": {\n    \"x\": \"y\"\n  }\n}\n"
	if string(out) != want {
		t.Fatalf("got\n%s", out)
	}
	if _, err := o.Child("a"); err == nil {
		t.Fatal("Child on a number succeeded")
	}
}

func TestRejectsTrailingData(t *testing.T) {
	if _, err := Parse([]byte(`{} {}`)); err == nil {
		t.Fatal("accepted trailing data")
	}
}
