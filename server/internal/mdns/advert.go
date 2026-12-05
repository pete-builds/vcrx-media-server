package mdns

import (
	"net/netip"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ServiceType is what the apps browse for.
const ServiceType = "_vcrx._tcp"

// TTLs from RFC 6762 section 10: two minutes for records that name a host
// (SRV, A), 75 minutes for the rest (PTR, TXT).
const (
	hostTTL  = 120
	otherTTL = 4500
)

var (
	local       = name{"local"}
	serviceName = name{"_vcrx", "_tcp", "local"}
)

// advert is everything this server says about itself, and nothing more: the
// service, its one instance, the SRV and TXT behind that, and an A record for
// a host name of its own. Every name is this server's; it never answers for
// another.
type advert struct {
	instance name // "<server name> (<id prefix>)._vcrx._tcp.local"
	host     name // "vcrx-<id prefix>.local"
	port     uint16
	txt      []string
}

// newAdvert builds the advert. The instance name carries the start of the
// server id, so two servers with the same name on one network still have
// different names, and no probing for conflicts is needed: the id is 128
// random bits.
func newAdvert(serverName, id, version string, port int) advert {
	short := id
	if len(short) > 6 {
		short = short[:6]
	}
	label := clean(serverName)
	if label == "" {
		label = "VCRX"
	}
	suffix := " (" + short + ")"
	label = clip(label, 63-len(suffix)) + suffix
	hostID := id
	if len(hostID) > 12 {
		hostID = hostID[:12]
	}
	return advert{
		instance: append(name{label}, serviceName...),
		host:     append(name{"vcrx-" + hostID}, local...),
		port:     uint16(port), //nolint:gosec // the main port, checked by config
		// TXT carries only what an app needs to list and reach the server.
		txt: []string{
			"name=" + clip(clean(serverName), 200),
			"id=" + id,
			"version=" + clip(clean(version), 64),
			"port=" + strconv.Itoa(port),
			"path=/",
		},
	}
}

// clean drops control characters and invalid UTF-8 and trims spaces.
func clean(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// clip cuts s to at most n bytes without splitting a character.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return strings.TrimSpace(s[:n])
}

func (a advert) ptr(ttl uint32) record {
	return record{name: serviceName, rtype: typePTR, ttl: ttl, data: nameData(a.instance)}
}

func (a advert) srv(ttl uint32) record {
	return record{name: a.instance, rtype: typeSRV, flush: true, ttl: ttl, data: srvData(a.port, a.host)}
}

func (a advert) txtRecord(ttl uint32) record {
	return record{name: a.instance, rtype: typeTXT, flush: true, ttl: ttl, data: txtData(a.txt)}
}

func (a advert) aRecords(addrs []netip.Addr, ttl uint32) []record {
	out := make([]record, 0, len(addrs))
	for _, ad := range addrs {
		out = append(out, record{name: a.host, rtype: typeA, flush: true, ttl: ttl, data: aData(ad)})
	}
	return out
}

// all is every record, for an announcement (ttl scale 1) or a goodbye (0).
func (a advert) all(addrs []netip.Addr, goodbye bool) []record {
	t := func(v uint32) uint32 {
		if goodbye {
			return 0
		}
		return v
	}
	return append([]record{a.ptr(t(otherTTL)), a.srv(t(hostTTL)), a.txtRecord(t(otherTTL))}, a.aRecords(addrs, t(hostTTL))...)
}

// asks reports whether qq is a question this advert answers.
func (a advert) asks(qq question) bool {
	if qq.class != classIN && qq.class != classANY {
		return false
	}
	anyType := qq.qtype == typeANY
	switch {
	case qq.name.equal(serviceName) && (anyType || qq.qtype == typePTR):
		return true
	case qq.name.equal(a.instance):
		return anyType || qq.qtype == typeSRV || qq.qtype == typeTXT
	case qq.name.equal(a.host):
		return anyType || qq.qtype == typeA
	}
	return false
}

// answer is the reply to q from an asker on the interface whose addresses are
// addrs: the records it asked for, plus the ones it will need next as
// additional records (RFC 6763 section 12). ok is false when nothing asked is
// this server's. unicast is true when every question answered asked for a
// unicast reply (the QU bit).
func (a advert) answer(q query, addrs []netip.Addr) (answers, extra []record, unicast, ok bool) {
	var wantPTR, wantSRV, wantTXT, wantA bool
	unicast = true
	for _, qq := range q.questions {
		if qq.class != classIN && qq.class != classANY {
			continue
		}
		anyType := qq.qtype == typeANY
		hit := false
		switch {
		case qq.name.equal(serviceName) && (anyType || qq.qtype == typePTR):
			wantPTR, hit = true, true
		case qq.name.equal(a.instance):
			if anyType || qq.qtype == typeSRV {
				wantSRV, hit = true, true
			}
			if anyType || qq.qtype == typeTXT {
				wantTXT, hit = true, true
			}
		case qq.name.equal(a.host) && (anyType || qq.qtype == typeA):
			wantA, hit = true, true
		}
		if hit && !qq.unicast {
			unicast = false
		}
	}
	if !wantPTR && !wantSRV && !wantTXT && !wantA {
		return nil, nil, false, false
	}
	if wantPTR {
		answers = append(answers, a.ptr(otherTTL))
	}
	if wantSRV {
		answers = append(answers, a.srv(hostTTL))
	}
	if wantTXT {
		answers = append(answers, a.txtRecord(otherTTL))
	}
	if wantA {
		answers = append(answers, a.aRecords(addrs, hostTTL)...)
	}
	// What the asker will look up next, unless it is already answered.
	if wantPTR && !wantSRV {
		extra = append(extra, a.srv(hostTTL))
	}
	if wantPTR && !wantTXT {
		extra = append(extra, a.txtRecord(otherTTL))
	}
	if (wantPTR || wantSRV) && !wantA {
		extra = append(extra, a.aRecords(addrs, hostTTL)...)
	}
	return answers, extra, unicast, true
}
