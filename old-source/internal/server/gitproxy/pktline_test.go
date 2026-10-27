// SPDX-License-Identifier: Apache-2.0

package gitproxy

import (
	"reflect"
	"strings"
	"testing"
)

func TestReadPkts(t *testing.T) {
	ok := []struct {
		in   string
		want []pkt
	}{
		{"", nil},
		{"0012command=fetch\n00010009done\n0000", []pkt{{data: "command=fetch\n"}, {data: "0001", special: true},
			{data: "done\n"}, {data: "0000", special: true}}},
		{"00020004", []pkt{{data: "0002", special: true}, {data: ""}}},
		{"000Ahave x", []pkt{{data: "have x"}}}, // 0x0A bytes: four of length, six of data
	}
	for _, c := range ok {
		got, err := readPkts([]byte(c.in))
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("readPkts(%q) = %+v, %v; want %+v", c.in, got, err, c.want)
		}
	}
	for _, in := range []string{"000", "0003", "0005", "0009done", "fff1" + strings.Repeat("x", 65517), "+004", "0x04", "zzzz"} {
		if got, err := readPkts([]byte(in)); err == nil {
			t.Errorf("readPkts(%.20q) = %+v, want an error", in, got)
		}
	}
}

func TestWritePkts(t *testing.T) {
	got := string(writePkts([]pkt{{data: "command=fetch\n"}, {data: delimPkt, special: true}, {data: "done"},
		{data: flushPkt, special: true}, {data: responseEndPkt, special: true}}))
	if want := "0012command=fetch\n00010008done00000002"; got != want {
		t.Fatalf("writePkts = %q, want %q", got, want)
	}
}
