package mdns

import (
	"encoding/binary"
	"errors"
	"net/netip"
)

// DNS record types and classes this responder knows.
const (
	typeA    = 1
	typePTR  = 12
	typeTXT  = 16
	typeSRV  = 33
	typeANY  = 255
	classIN  = 1
	classANY = 255

	// unicastBit in a question's class asks for a unicast reply (QU, RFC
	// 6762 section 5.4); cacheFlush in an answer's class says the record
	// replaces what a cache holds for that name and type (section 10.2).
	unicastBit = 0x8000
	cacheFlush = 0x8000

	headerLen    = 12
	maxNameLen   = 255
	maxQuestions = 64
	maxJumps     = 64
)

// errMalformed is any packet that is not a well formed query: it gets no
// reply at all.
var errMalformed = errors.New("malformed DNS packet")

// name is a domain name as its labels, each as sent. Labels compare without
// regard to ASCII case (RFC 6762 section 16).
type name []string

func (n name) equal(o name) bool {
	if len(n) != len(o) {
		return false
	}
	for i := range n {
		if !equalFoldASCII(n[i], o[i]) {
			return false
		}
	}
	return true
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// question is one entry of a query's question section.
type question struct {
	name    name
	qtype   uint16
	class   uint16 // without the unicast bit
	unicast bool   // the QU bit
}

// query is what this responder reads from a packet: its id and questions.
// Answer, authority and additional sections are not read (known-answer
// suppression is not done; the rate limits bound what that costs).
type query struct {
	id        uint16
	questions []question
}

// parseQuery reads a DNS query. Anything that is not a well formed standard
// query (a response, another opcode, a truncated or looping name, a
// question cut short, no questions or too many) is refused whole.
func parseQuery(b []byte) (query, error) {
	if len(b) < headerLen {
		return query{}, errMalformed
	}
	flags := binary.BigEndian.Uint16(b[2:4])
	if flags&0x8000 != 0 { // QR: a response, not a query
		return query{}, errMalformed
	}
	if (flags>>11)&0xf != 0 { // OPCODE: only standard queries
		return query{}, errMalformed
	}
	qd := int(binary.BigEndian.Uint16(b[4:6]))
	if qd == 0 || qd > maxQuestions {
		return query{}, errMalformed
	}
	q := query{id: binary.BigEndian.Uint16(b[0:2])}
	off := headerLen
	for range qd {
		n, next, err := readName(b, off)
		if err != nil {
			return query{}, err
		}
		if next+4 > len(b) {
			return query{}, errMalformed
		}
		qt := binary.BigEndian.Uint16(b[next : next+2])
		qc := binary.BigEndian.Uint16(b[next+2 : next+4])
		q.questions = append(q.questions, question{name: n, qtype: qt, class: qc &^ unicastBit, unicast: qc&unicastBit != 0})
		off = next + 4
	}
	return q, nil
}

// readName reads a possibly compressed name at off. It returns the labels and
// the offset just past the name where it started (past the first pointer, if
// any). A pointer must point strictly backwards, before the byte it sits at,
// and past the header, so pointers alone cannot loop; a loop through labels
// grows the name, which may be at most 255 bytes as written out. A cap on
// jumps backs both up.
func readName(b []byte, off int) (name, int, error) {
	var labels name
	end := -1
	total := 0
	for jumps := 0; ; {
		if off < 0 || off >= len(b) {
			return nil, 0, errMalformed
		}
		c := int(b[off])
		switch c & 0xc0 {
		case 0x00:
			if c == 0 {
				if end < 0 {
					end = off + 1
				}
				if total+1 > maxNameLen {
					return nil, 0, errMalformed
				}
				return labels, end, nil
			}
			if off+1+c > len(b) {
				return nil, 0, errMalformed
			}
			total += 1 + c
			if total+1 > maxNameLen {
				return nil, 0, errMalformed
			}
			labels = append(labels, string(b[off+1:off+1+c]))
			off += 1 + c
		case 0xc0:
			if off+1 >= len(b) {
				return nil, 0, errMalformed
			}
			ptr := (c&0x3f)<<8 | int(b[off+1])
			if jumps++; ptr >= off || ptr < headerLen || jumps > maxJumps {
				return nil, 0, errMalformed
			}
			if end < 0 {
				end = off + 2
			}
			off = ptr
		default: // 0x40 and 0x80 are not label types anyone uses
			return nil, 0, errMalformed
		}
	}
}

// record is one resource record this responder sends.
type record struct {
	name  name
	rtype uint16
	flush bool // a unique record: set the cache-flush bit (multicast only)
	ttl   uint32
	data  []byte
}

// message builds a response. Names are written in full, never compressed:
// the few records sent fit easily in one packet.
type message struct {
	id        uint16
	questions []question // echoed only in a legacy unicast reply
	answers   []record
	extra     []record
}

// encode writes the message. legacy is a reply to a legacy unicast query
// (RFC 6762 section 6.7): TTLs at most 10 seconds and no cache-flush bits.
func (m message) encode(legacy bool) []byte {
	b := make([]byte, headerLen, 512)
	binary.BigEndian.PutUint16(b[0:2], m.id)
	binary.BigEndian.PutUint16(b[2:4], 0x8400)                   // QR and AA
	binary.BigEndian.PutUint16(b[4:6], uint16(len(m.questions))) //nolint:gosec // at most maxQuestions
	binary.BigEndian.PutUint16(b[6:8], uint16(len(m.answers)))   //nolint:gosec // a handful
	binary.BigEndian.PutUint16(b[10:12], uint16(len(m.extra)))   //nolint:gosec // a handful
	for _, q := range m.questions {
		b = appendName(b, q.name)
		b = binary.BigEndian.AppendUint16(b, q.qtype)
		b = binary.BigEndian.AppendUint16(b, q.class)
	}
	for _, rs := range [][]record{m.answers, m.extra} {
		for _, r := range rs {
			b = appendName(b, r.name)
			b = binary.BigEndian.AppendUint16(b, r.rtype)
			class := uint16(classIN)
			ttl := r.ttl
			if legacy {
				ttl = min(ttl, 10)
			} else if r.flush {
				class |= cacheFlush
			}
			b = binary.BigEndian.AppendUint16(b, class)
			b = binary.BigEndian.AppendUint32(b, ttl)
			b = binary.BigEndian.AppendUint16(b, uint16(len(r.data))) //nolint:gosec // rdata is built here, well under 64 KiB
			b = append(b, r.data...)
		}
	}
	return b
}

// appendName writes a name uncompressed. Labels are already checked to be 1
// to 63 bytes.
func appendName(b []byte, n name) []byte {
	for _, l := range n {
		b = append(b, byte(len(l))) //nolint:gosec // labels are 1 to 63 bytes: parsed ones by their 6 bit length, built ones clipped
		b = append(b, l...)
	}
	return append(b, 0)
}

func nameData(n name) []byte { return appendName(nil, n) }

func srvData(port uint16, target name) []byte {
	b := make([]byte, 6, 6+64)
	binary.BigEndian.PutUint16(b[4:6], port) // priority and weight 0
	return appendName(b, target)
}

// txtData writes TXT strings, each at most 255 bytes (callers clip them).
func txtData(strs []string) []byte {
	var b []byte
	for _, s := range strs {
		b = append(b, byte(len(s))) //nolint:gosec // TXT strings are clipped to at most 255 bytes
		b = append(b, s...)
	}
	return b
}

func aData(a netip.Addr) []byte {
	v := a.As4()
	return v[:]
}
