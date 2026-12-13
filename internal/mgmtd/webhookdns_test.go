package mgmtd

import (
	"fmt"
	"net/netip"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

// TestDNSAnswers (#878): the A and AAAA records of a response, through a
// CNAME, and nothing from an empty (NXDOMAIN) answer.
func TestDNSAnswers(t *testing.T) {
	t.Parallel()
	name := dnsmessage.MustNewName("chat-bot.t.ts.net.")
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{Response: true, ID: 7})
	b.StartQuestions()
	b.Question(dnsmessage.Question{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET})
	b.StartAnswers()
	hdr := func(typ dnsmessage.Type) dnsmessage.ResourceHeader {
		return dnsmessage.ResourceHeader{Name: name, Type: typ, Class: dnsmessage.ClassINET, TTL: 60}
	}
	b.CNAMEResource(hdr(dnsmessage.TypeCNAME), dnsmessage.CNAMEResource{CNAME: dnsmessage.MustNewName("bot.t.ts.net.")})
	b.AResource(hdr(dnsmessage.TypeA), dnsmessage.AResource{A: [4]byte{100, 111, 0, 2}})
	b.AAAAResource(hdr(dnsmessage.TypeAAAA), dnsmessage.AAAAResource{AAAA: netip.MustParseAddr("fd7a:115c:a1e0::2").As16()})
	msg, err := b.Finish()
	if err != nil {
		t.Fatal(err)
	}
	as, err := dnsAnswers(msg)
	if err != nil || fmt.Sprint(as) != "[100.111.0.2 fd7a:115c:a1e0::2]" {
		t.Fatalf("answers: %v %v", as, err)
	}

	b = dnsmessage.NewBuilder(nil, dnsmessage.Header{Response: true, RCode: dnsmessage.RCodeNameError})
	b.StartQuestions()
	b.Question(dnsmessage.Question{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET})
	msg, _ = b.Finish()
	if as, err := dnsAnswers(msg); err != nil || len(as) != 0 {
		t.Fatalf("nxdomain: %v %v", as, err)
	}
	if _, err := dnsAnswers([]byte("not a dns message")); err == nil {
		t.Fatal("garbage parsed")
	}
}
