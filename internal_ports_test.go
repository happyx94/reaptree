// Copyright 2026 happyx94
// SPDX-License-Identifier: Apache-2.0

package reaptree

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"slices"
	"testing"
)

func TestParseProcNet(t *testing.T) {
	tcp := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:0BB8 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 41234 1 0000000000000000 100 0 0 10 0
   1: 0100007F:0BB8 0100007F:D431 01 00000000:00000000 00:00000000 00000000  1000        0 41299 1 0000000000000000 20 4 30 10 -1
   2: 0100007F:D431 0100007F:0BB8 01 00000000:00000000 00:00000000 00000000  1000        0 41300 1 0000000000000000 20 4 30 10 -1
   3: 00000000:7530 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 50000 1 0000000000000000 100 0 0 10 0
   4: 00000000:0BB8 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 0 1 0000000000000000 100 0 0 10 0
`
	// 3000 = 0x0BB8: the listener only, not the connection to it, the
	// client's port, 30000 (0x7530) or a row without an inode.
	if got := parseProcNet([]byte(tcp), 3000, TCP); !slices.Equal(got, []string{"41234"}) {
		t.Errorf("tcp 3000 = %v", got)
	}
	if got := parseProcNet([]byte(tcp), 30000, TCP); !slices.Equal(got, []string{"50000"}) {
		t.Errorf("tcp 30000 = %v", got)
	}
	tcp6 := `  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000000000000000000000000000:1F90 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 777 1 0000000000000000 100 0 0 10 0
`
	if got := parseProcNet([]byte(tcp6), 8080, TCP); !slices.Equal(got, []string{"777"}) {
		t.Errorf("tcp6 8080 = %v", got)
	}
	udp := `   sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref pointer drops
  100: 00000000:14E9 00000000:0000 07 00000000:00000000 00:00000000 00000000   101        0 9001 2 0000000000000000 0
  101: 0100007F:9C40 08080808:14E9 01 00000000:00000000 00:00000000 00000000  1000        0 9002 2 0000000000000000 0
`
	// 5353 = 0x14E9; the second socket only has 5353 as its remote port
	if got := parseProcNet([]byte(udp), 5353, UDP); !slices.Equal(got, []string{"9001"}) {
		t.Errorf("udp 5353 = %v", got)
	}
	if got := parseProcNet(nil, 5353, UDP); got != nil {
		t.Errorf("empty = %v", got)
	}
}

func TestParseLsof(t *testing.T) {
	out := "p4312\nf23\nn*:3000\nf24\nn[::1]:3000\np4400\nf5\nn127.0.0.1:30000\np4500\nf7\nn127.0.0.1:51000->127.0.0.1:3000\np4600\nf9\nn127.0.0.1:3000\r\npbad\nn*:3000\n"
	if got := parseLsof([]byte(out), 3000); !slices.Equal(got, []int{4312, 4600}) {
		t.Errorf("parseLsof = %v", got)
	}
	if got := parseLsof(nil, 3000); got != nil {
		t.Errorf("empty = %v", got)
	}
}

// row builds one table row with the given port, pid and state.
func row(l ipTableLayout, port uint16, pid, state uint32) []byte {
	r := make([]byte, l.rowSize)
	binary.BigEndian.PutUint16(r[l.portOff:], port)
	binary.LittleEndian.PutUint32(r[l.pidOff:], pid)
	if l.stateOff >= 0 {
		binary.LittleEndian.PutUint32(r[l.stateOff:], state)
	}
	return r
}

func table(rows ...[]byte) []byte {
	buf := binary.LittleEndian.AppendUint32(nil, uint32(len(rows)))
	for _, r := range rows {
		buf = append(buf, r...)
	}
	return buf
}

func TestParseIPTable(t *testing.T) {
	for _, l := range []ipTableLayout{tcp4Layout, tcp6Layout} {
		buf := table(
			row(l, 3000, 100, mibTCPStateListen),
			row(l, 3000, 200, 5), // established
			row(l, 30000, 300, mibTCPStateListen),
			row(l, 3000, 0, mibTCPStateListen),
			row(l, 3000, 4, mibTCPStateListen),
		)
		if got := parseIPTable(buf, l, 3000); !slices.Equal(got, []int{100, 4}) {
			t.Errorf("tcp rowSize %d: %v", l.rowSize, got)
		}
		// a count larger than the buffer stops at the end
		binary.LittleEndian.PutUint32(buf, 1000)
		if got := parseIPTable(buf, l, 30000); !slices.Equal(got, []int{300}) {
			t.Errorf("tcp rowSize %d, short buffer: %v", l.rowSize, got)
		}
	}
	for _, l := range []ipTableLayout{udp4Layout, udp6Layout} {
		buf := table(row(l, 5353, 10, 0), row(l, 53, 20, 0))
		if got := parseIPTable(buf, l, 5353); !slices.Equal(got, []int{10}) {
			t.Errorf("udp rowSize %d: %v", l.rowSize, got)
		}
	}
	if got := parseIPTable([]byte{1, 0}, tcp4Layout, 1); got != nil {
		t.Errorf("tiny buffer = %v", got)
	}
}

func TestCheckPort(t *testing.T) {
	for _, c := range []struct {
		port  int
		proto Protocol
		ok    bool
	}{
		{1, TCP, true}, {65535, UDP, true}, {0, TCP, false}, {65536, TCP, false}, {-1, UDP, false}, {80, "sctp", false}, {80, "", false},
	} {
		if err := checkPort(c.port, c.proto); (err == nil) != c.ok {
			t.Errorf("checkPort(%d, %q) = %v", c.port, c.proto, err)
		}
	}
}

func TestPortOwnerError(t *testing.T) {
	var err error = &PortOwnerError{Port: 80, Protocol: TCP}
	if !errors.Is(err, fs.ErrPermission) {
		t.Error("PortOwnerError should match fs.ErrPermission")
	}
	if got := err.Error(); got != "reaptree: tcp port 80 is in use, but its owner is not visible to this user" {
		t.Errorf("Error() = %q", got)
	}
}
