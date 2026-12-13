package domain

import "testing"

func TestContiguousUpto(t *testing.T) {
	cases := []struct {
		name string
		from int
		seqs []int
		want int
	}{
		{"empty", -1, nil, -1},
		{"first chunk", -1, []int{0, 1, 2, 3}, 3},
		{"gap stops ack", -1, []int{0, 1, 2, 5, 6}, 2},
		{"missing first row", -1, []int{1, 2, 3}, -1},
		{"continues after previous ack", 19, []int{20, 21, 22}, 22},
		{"duplicates ignored", -1, []int{0, 0, 1, 1, 2}, 2},
		{"already acked rows skipped", 5, []int{3, 4, 5, 6}, 6},
	}
	for _, c := range cases {
		if got := ContiguousUpto(c.from, c.seqs); got != c.want {
			t.Errorf("%s: got %d want %d", c.name, got, c.want)
		}
	}
}

func TestScope(t *testing.T) {
	d := &Device{TenantID: "t1", DepartmentID: "d1"}
	if !(Scope{TenantID: "t1", All: true}).Allows(d) {
		t.Error("tenant-wide scope should allow")
	}
	if (Scope{TenantID: "t1", Departments: []string{"d2"}}).Allows(d) {
		t.Error("other department must be denied")
	}
	if (Scope{TenantID: "t2", All: true}).Allows(d) {
		t.Error("other tenant must be denied")
	}
	if (Scope{TenantID: "t1"}).Allows(d) {
		t.Error("non-admin scope with no departments must see nothing")
	}
}
