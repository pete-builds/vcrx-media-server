package mdns

import (
	"encoding/binary"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

const testID = "0123456789abcdef0123456789abcdef"

// buildQuery writes a query with the given questions (names uncompressed).
func buildQuery(id uint16, qs ...question) []byte {
	b := make([]byte, headerLen)
	binary.BigEndian.PutUint16(b[0:2], id)
	binary.BigEndian.PutUint16(b[4:6], uint16(len(qs))) //nolint:gosec // tests
	for _, q := range qs {
		b = appendName(b, q.name)
		b = binary.BigEndian.AppendUint16(b, q.qtype)
		c := q.class
		if q.unicast {
			c |= unicastBit
		}
		b = binary.BigEndian.AppendUint16(b, c)
	}
	return b
}

func q(n name, t uint16) question { return question{name: n, qtype: t, class: classIN} }

// header is a 12 byte header with qdcount n.
func header(n uint16) []byte {
	b := make([]byte, headerLen)
	binary.BigEndian.PutUint16(b[4:6], n)
	return b
}

func TestParseQuery(t *testing.T) {
	t.Parallel()
	got, err := parseQuery(buildQuery(7, q(serviceName, typePTR), question{name: name{"x", "local"}, qtype: typeA, class: classIN, unicast: true}))
	if err != nil {
		t.Fatal(err)
	}
	if got.id != 7 || len(got.questions) != 2 || !got.questions[0].name.equal(serviceName) || got.questions[0].qtype != typePTR ||
		got.questions[0].unicast || !got.questions[1].unicast || got.questions[1].class != classIN {
		t.Fatalf("parsed %+v", got)
	}
	// A second question whose name is a pointer back to the first's, and a
	// third that is a label then a pointer, as real resolvers compress.
	b := header(3)
	b = appendName(b, serviceName)
	b = binary.BigEndian.AppendUint16(b, typePTR)
	b = binary.BigEndian.AppendUint16(b, classIN)
	b = append(b, 0xc0, headerLen)
	b = binary.BigEndian.AppendUint16(b, typeSRV)
	b = binary.BigEndian.AppendUint16(b, classIN)
	b = append(b, 3, 'a', 'b', 'c', 0xc0, headerLen)
	b = binary.BigEndian.AppendUint16(b, typeTXT)
	b = binary.BigEndian.AppendUint16(b, classIN)
	got, err = parseQuery(b)
	if err != nil {
		t.Fatal(err)
	}
	if !got.questions[1].name.equal(serviceName) || got.questions[1].qtype != typeSRV ||
		!got.questions[2].name.equal(append(name{"abc"}, serviceName...)) || got.questions[2].qtype != typeTXT {
		t.Fatalf("compressed: %+v", got.questions)
	}
	// Names compare without regard to ASCII case, and only ASCII case.
	if !(name{"_VCRX", "_Tcp", "LOCAL"}).equal(serviceName) || (name{"_vcrx", "_tcp"}).equal(serviceName) ||
		(name{"é"}).equal(name{"É"}) {
		t.Fatal("name comparison")
	}
}

// Every malformed packet is refused whole: no panic, no partial query.
func TestParseQueryRefusesMalformed(t *testing.T) {
	t.Parallel()
	good := buildQuery(1, q(serviceName, typePTR))
	withFlags := func(f uint16) []byte {
		b := slices.Clone(good)
		binary.BigEndian.PutUint16(b[2:4], f)
		return b
	}
	withName := func(raw ...byte) []byte {
		b := header(1)
		b = append(b, raw...)
		return append(b, 0, typePTR, 0, classIN)
	}
	long := header(1)
	for range 5 {
		long = append(long, 63)
		long = append(long, strings.Repeat("a", 63)...)
	}
	long = append(long, 0, 0, typePTR, 0, classIN)
	cases := map[string][]byte{
		"empty":                    nil,
		"short header":             good[:11],
		"a response":               withFlags(0x8400),
		"another opcode":           withFlags(4 << 11),
		"no questions":             header(0),
		"too many questions":       append(header(65), good[headerLen:]...),
		"more questions than sent": append(header(2), good[headerLen:]...),
		"label past the end":       append(header(1), 10, 'a', 'b'),
		"no type and class":        good[:len(good)-4],
		"half a class":             good[:len(good)-1],
		"pointer forward":          withName(0xc0, 20),
		"pointer to itself":        withName(0xc0, headerLen),
		"pointer into the header":  withName(0xc0, 2),
		"pointer cut short":        append(header(1), 0xc0),
		// A label, then a pointer back to that label: it never ends but by
		// growing past 255 bytes.
		"loop through a label":   withName(1, 'a', 0xc0, headerLen),
		"label type 0x40":        withName(0x41, 'a'),
		"label type 0x80":        withName(0x81, 'a'),
		"name over 255 bytes":    long,
		"no terminating zero":    append(header(1), 1, 'a'),
		"truncated second label": append(header(1), 1, 'a', 3, 'b'),
	}
	// A pointer forward to a well formed name: refused for pointing forward,
	// not for what it points at.
	fwd := header(1)
	fwd = append(fwd, 0xc0, 18, 0, typePTR, 0, classIN, 1, 'a', 0)
	cases["pointer forward to a real name"] = fwd
	cases["a chain of 90 pointers"] = pointerChain(90)
	for what, b := range cases {
		// As the server reads it: the packet at the start of a large buffer
		// that still holds bytes after it, so a read past the end would find
		// something rather than panic.
		buf := make([]byte, maxPacket)
		n := copy(buf, b)
		for _, p := range [][]byte{slices.Clip(b), buf[:n]} {
			if got, err := parseQuery(p); err == nil {
				t.Errorf("%s: parsed %+v, want refused", what, got)
			}
		}
	}
	// The controls: the packet the cases were cut from parses, and so does
	// a short chain of pointers, each strictly backwards.
	if _, err := parseQuery(good); err != nil {
		t.Fatalf("the good query: %v", err)
	}
	if got, err := parseQuery(pointerChain(20)); err != nil || len(got.questions) != 2 {
		t.Fatalf("a chain of 20 pointers: %+v %v", got, err)
	}
}

// pointerChain is a query whose second question's name is a chain of n
// pointers, each to the one before, hidden in the first question's labels
// and ending at a zero byte (the root name).
func pointerChain(n int) []byte {
	b := header(2)
	labelAt := len(b) // where the current label's length byte is
	b = append(b, 0)
	room := func(k int) {
		// Start a new label when this one cannot take k more bytes.
		if used := len(b) - labelAt - 1; used+k > 63 {
			b[labelAt] = byte(used)
			labelAt = len(b)
			b = append(b, 0)
		}
	}
	room(1)
	prev := len(b)
	b = append(b, 0) // what the chain ends at
	for range n {
		room(2)
		at := len(b)
		b = append(b, 0xc0|byte(prev>>8), byte(prev))
		prev = at
	}
	b[labelAt] = byte(len(b) - labelAt - 1)
	b = append(b, 0, 0, typePTR, 0, classIN)
	return append(b, 0xc0|byte(prev>>8), byte(prev), 0, typePTR, 0, classIN)
}

// Fuzzed packets never panic, and whatever parses re-encodes as names of at
// most 255 bytes.
func FuzzParseQuery(f *testing.F) {
	f.Add(buildQuery(1, q(serviceName, typePTR)))
	f.Add(append(header(1), 1, 'a', 0xc0, headerLen, 0, 12, 0, 1))
	f.Add(append(header(2), 0xc0, 13, 0xc0, 12))
	f.Add(pointerChain(20))
	f.Fuzz(func(t *testing.T, b []byte) {
		got, err := parseQuery(b)
		if err != nil {
			return
		}
		for _, qq := range got.questions {
			if n := len(nameData(qq.name)); n > maxNameLen {
				t.Fatalf("a %d byte name parsed", n)
			}
		}
	})
}

// rr is a record read back from an encoded message.
type rr struct {
	name  name
	rtype uint16
	class uint16
	ttl   uint32
	data  []byte
}

// parseResponse reads a response this package wrote, for the tests.
func parseResponse(t *testing.T, b []byte) (id uint16, qs []question, answers, extra []rr) {
	t.Helper()
	if len(b) < headerLen || binary.BigEndian.Uint16(b[2:4]) != 0x8400 {
		t.Fatalf("not an authoritative response: % x", b[:min(len(b), 12)])
	}
	id = binary.BigEndian.Uint16(b[0:2])
	qd, an, ns, ar := int(binary.BigEndian.Uint16(b[4:6])), int(binary.BigEndian.Uint16(b[6:8])),
		int(binary.BigEndian.Uint16(b[8:10])), int(binary.BigEndian.Uint16(b[10:12]))
	if ns != 0 {
		t.Fatalf("authority records: %d", ns)
	}
	off := headerLen
	for range qd {
		n, next, err := readName(b, off)
		if err != nil {
			t.Fatal(err)
		}
		qs = append(qs, question{name: n, qtype: binary.BigEndian.Uint16(b[next:]), class: binary.BigEndian.Uint16(b[next+2:])})
		off = next + 4
	}
	read := func(count int) []rr {
		var out []rr
		for range count {
			n, next, err := readName(b, off)
			if err != nil {
				t.Fatal(err)
			}
			r := rr{name: n, rtype: binary.BigEndian.Uint16(b[next:]), class: binary.BigEndian.Uint16(b[next+2:]),
				ttl: binary.BigEndian.Uint32(b[next+4:])}
			dl := int(binary.BigEndian.Uint16(b[next+8:]))
			r.data = b[next+10 : next+10+dl]
			off = next + 10 + dl
			out = append(out, r)
		}
		return out
	}
	answers = read(an)
	extra = read(ar)
	if off != len(b) {
		t.Fatalf("%d bytes left over", len(b)-off)
	}
	return id, qs, answers, extra
}

func types(rs []rr) []uint16 {
	out := make([]uint16, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.rtype)
	}
	return out
}

func txtStrings(t *testing.T, data []byte) []string {
	t.Helper()
	var out []string
	for i := 0; i < len(data); {
		n := int(data[i])
		out = append(out, string(data[i+1:i+1+n]))
		i += 1 + n
	}
	return out
}

func TestAdvertNames(t *testing.T) {
	t.Parallel()
	ad := newAdvert("Den VCRX", testID, "1.2.3", 3750)
	if ad.instance[0] != "Den VCRX (012345)" || !ad.instance[1:].equal(serviceName) || ad.host[0] != "vcrx-0123456789ab" || ad.port != 3750 {
		t.Fatalf("advert %+v", ad)
	}
	want := []string{"name=Den VCRX", "id=" + testID, "version=1.2.3", "port=3750", "path=/"}
	if !slices.Equal(ad.txt, want) {
		t.Fatalf("TXT %q, want exactly %q", ad.txt, want)
	}
	// A long name with multibyte characters is cut to a 63 byte label on a
	// character boundary; control characters are dropped; no name is VCRX.
	long := newAdvert(strings.Repeat("é", 40)+"\x00\n", testID, "v\x01", 3750)
	if l := long.instance[0]; len(l) > 63 || !strings.HasSuffix(l, " (012345)") || !strings.HasPrefix(l, "éé") || strings.ContainsRune(l, 0xfffd) {
		t.Fatalf("long label %q (%d bytes)", l, len(l))
	}
	if long.txt[0] != "name="+strings.Repeat("é", 40) || long.txt[2] != "version=v" {
		t.Fatalf("long TXT %q", long.txt)
	}
	if empty := newAdvert("  \t", testID, "", 3750); empty.instance[0] != "VCRX (012345)" {
		t.Fatalf("empty name: %q", empty.instance[0])
	}
	for _, s := range newAdvert(strings.Repeat("x", 400), testID, strings.Repeat("y", 400), 65535).txt {
		if len(s) > 255 {
			t.Fatalf("a TXT string of %d bytes", len(s))
		}
	}
}

func TestAnswer(t *testing.T) {
	t.Parallel()
	ad := newAdvert("Den", testID, "1.2.3", 3750)
	addrs := []netip.Addr{netip.MustParseAddr("192.0.2.10")}
	ask := func(qs ...question) ([]uint16, []uint16, bool, bool) {
		an, ex, uni, ok := ad.answer(query{questions: qs}, addrs)
		return types(toRR(an)), types(toRR(ex)), uni, ok
	}
	for what, c := range map[string]struct {
		qs           []question
		answers, ext []uint16
	}{
		"browse (PTR)":      {[]question{q(serviceName, typePTR)}, []uint16{typePTR}, []uint16{typeSRV, typeTXT, typeA}},
		"browse, any type":  {[]question{q(serviceName, typeANY)}, []uint16{typePTR}, []uint16{typeSRV, typeTXT, typeA}},
		"resolve (SRV)":     {[]question{q(ad.instance, typeSRV)}, []uint16{typeSRV}, []uint16{typeA}},
		"resolve (TXT)":     {[]question{q(ad.instance, typeTXT)}, []uint16{typeTXT}, nil},
		"resolve, any type": {[]question{q(ad.instance, typeANY)}, []uint16{typeSRV, typeTXT}, []uint16{typeA}},
		"address (A)":       {[]question{q(ad.host, typeA)}, []uint16{typeA}, nil},
		"SRV and A at once": {[]question{q(ad.instance, typeSRV), q(ad.host, typeA)}, []uint16{typeSRV, typeA}, nil},
		"upper case":        {[]question{q(name{"_VCRX", "_TCP", "Local"}, typePTR)}, []uint16{typePTR}, []uint16{typeSRV, typeTXT, typeA}},
		"class ANY":         {[]question{{name: serviceName, qtype: typePTR, class: classANY}}, []uint16{typePTR}, []uint16{typeSRV, typeTXT, typeA}},
	} {
		an, ex, _, ok := ask(c.qs...)
		if !ok || !slices.Equal(an, c.answers) || !slices.Equal(ex, c.ext) {
			t.Errorf("%s: answers %v extra %v ok %v; want %v and %v", what, an, ex, ok, c.answers, c.ext)
		}
	}
	// Nothing that is not this server's own: other services, instances and
	// hosts, other types for its names, other classes.
	for what, qq := range map[string]question{
		"another service":         q(name{"_http", "_tcp", "local"}, typePTR),
		"service enumeration":     q(name{"_services", "_dns-sd", "_udp", "local"}, typePTR),
		"another instance":        q(append(name{"Other (abcdef)"}, serviceName...), typeSRV),
		"another host":            q(name{"nas", "local"}, typeA),
		"AAAA for its host":       q(ad.host, 28),
		"SRV asked of its host":   q(ad.host, typeSRV),
		"A asked of the instance": q(ad.instance, typeA),
		"the service, class CH":   {name: serviceName, qtype: typePTR, class: 3},
		"a suffix of its service": q(name{"_tcp", "local"}, typePTR),
	} {
		if an, ex, _, ok := ask(qq); ok || len(an)+len(ex) != 0 {
			t.Errorf("%s: answered %v %v", what, an, ex)
		}
	}
	// QU: unicast only when every question answered asked for it.
	qu := q(serviceName, typePTR)
	qu.unicast = true
	if _, _, uni, _ := ask(qu); !uni {
		t.Error("a QU question did not ask for unicast")
	}
	if _, _, uni, _ := ask(qu, q(ad.host, typeA)); uni {
		t.Error("a QU and a QM question together went unicast")
	}
	if _, _, uni, _ := ask(qu, q(name{"nas", "local"}, typeA)); !uni {
		t.Error("an unanswered QM question made a QU answer multicast")
	}
	// The A record holds the asker's interface's address.
	an, _, _, _ := ad.answer(query{questions: []question{q(ad.host, typeA)}}, addrs)
	if len(an) != 1 || netip.AddrFrom4([4]byte(an[0].data)) != addrs[0] || !an[0].flush || an[0].ttl != hostTTL {
		t.Fatalf("A record %+v", an)
	}
}

func toRR(rs []record) []rr {
	out := make([]rr, 0, len(rs))
	for _, r := range rs {
		out = append(out, rr{name: r.name, rtype: r.rtype, ttl: r.ttl, data: r.data})
	}
	return out
}

// An encoded answer reads back: names in full, the cache-flush bit only on
// unique records, TTLs capped for a legacy reply, the question echoed.
func TestEncode(t *testing.T) {
	t.Parallel()
	ad := newAdvert("Den", testID, "1.2.3", 3750)
	addrs := []netip.Addr{netip.MustParseAddr("192.0.2.10")}
	an, ex, _, _ := ad.answer(query{questions: []question{q(serviceName, typePTR)}}, addrs)
	id, qs, answers, extra := parseResponse(t, message{answers: an, extra: ex}.encode(false))
	if id != 0 || len(qs) != 0 || len(answers) != 1 || len(extra) != 3 {
		t.Fatalf("multicast reply: id %d, %d questions, %d answers, %d extra", id, len(qs), len(answers), len(extra))
	}
	ptr := answers[0]
	if !ptr.name.equal(serviceName) || ptr.class != classIN || ptr.ttl != otherTTL {
		t.Fatalf("PTR %+v", ptr)
	}
	if target, _, err := readName(append(make([]byte, headerLen), ptr.data...), headerLen); err != nil || !target.equal(ad.instance) {
		t.Fatalf("PTR target %v %v", target, err)
	}
	srv, txt, a := extra[0], extra[1], extra[2]
	if srv.class != classIN|cacheFlush || binary.BigEndian.Uint16(srv.data[4:6]) != 3750 {
		t.Fatalf("SRV %+v", srv)
	}
	if target, _, err := readName(append(make([]byte, headerLen), srv.data[6:]...), headerLen); err != nil || !target.equal(ad.host) {
		t.Fatalf("SRV target %v %v", target, err)
	}
	if got := txtStrings(t, txt.data); !slices.Equal(got, ad.txt) || txt.class != classIN|cacheFlush {
		t.Fatalf("TXT %q", got)
	}
	if !a.name.equal(ad.host) || netip.AddrFrom4([4]byte(a.data)) != addrs[0] || a.ttl != hostTTL {
		t.Fatalf("A %+v", a)
	}

	asked := []question{q(serviceName, typePTR)}
	id, qs, answers, extra = parseResponse(t, message{id: 0x1234, questions: asked, answers: an, extra: ex}.encode(true))
	if id != 0x1234 || len(qs) != 1 || !qs[0].name.equal(serviceName) || qs[0].qtype != typePTR || qs[0].class != classIN {
		t.Fatalf("legacy reply: id %x, questions %+v", id, qs)
	}
	for _, r := range append(answers, extra...) {
		if r.ttl > 10 || r.class != classIN {
			t.Fatalf("legacy record %+v: want TTL at most 10 and no cache-flush bit", r)
		}
	}

	// A goodbye is every record with TTL 0.
	_, _, answers, _ = parseResponse(t, message{answers: ad.all(addrs, true)}.encode(false))
	if !slices.Equal(types(answers), []uint16{typePTR, typeSRV, typeTXT, typeA}) {
		t.Fatalf("goodbye records %v", types(answers))
	}
	for _, r := range answers {
		if r.ttl != 0 {
			t.Fatalf("goodbye %d has TTL %d", r.rtype, r.ttl)
		}
	}
}
