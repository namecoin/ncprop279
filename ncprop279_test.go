package main

import (
	"io"
	"os"
	"reflect"
	"testing"

	"github.com/miekg/dns"
)

type testQuery struct {
	name  string
	qtype uint16
}

type testResponse struct {
	rcode  int
	answer []dns.RR
}

type recordingEngine struct {
	queries   []testQuery
	responses map[testQuery]testResponse
}

func (e *recordingEngine) ServeDNS(w dns.ResponseWriter, req *dns.Msg) {
	q := testQuery{name: req.Question[0].Name, qtype: req.Question[0].Qtype}
	e.queries = append(e.queries, q)

	response := e.responses[q]
	res := new(dns.Msg)
	res.SetReply(req)
	res.Rcode = response.rcode
	res.Answer = response.answer
	if err := w.WriteMsg(res); err != nil {
		panic(err)
	}
}

func captureStdout(t *testing.T, f func()) string {
	t.Helper()

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = oldStdout }()

	f()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	output, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	return string(output)
}

func TestDarknetResolutionProcessesTLS(t *testing.T) {
	const i2pDestination = "e7vyuwkyt6fxy3vt6deczn3yj5a52anmy2s6dtb55di2nhsdivtq.b32.i2p"
	const onionDestination = "6cbn4rskfdr647otej7gpqlmpqcmj723vg2eoeuu7ljbwu6cpdebozyd.onion"

	tests := []struct {
		name       string
		cfg        Config
		second     testQuery
		answer     dns.RR
		wantOutput string
	}{
		{
			name:   "I2P only",
			cfg:    Config{OnlyI2P: true},
			second: testQuery{name: "_i2p.testls.bit.", qtype: dns.TypeTXT},
			answer: &dns.TXT{
				Hdr: dns.RR_Header{Name: "_i2p.testls.bit.", Rrtype: dns.TypeTXT, Class: dns.ClassINET},
				Txt: []string{i2pDestination},
			},
			wantOutput: "RESOLVED 1 0 " + i2pDestination + "\n",
		},
		{
			name:   "onion only",
			cfg:    Config{OnlyOnion: true},
			second: testQuery{name: "_tor.testls.bit.", qtype: dns.TypeTXT},
			answer: &dns.TXT{
				Hdr: dns.RR_Header{Name: "_tor.testls.bit.", Rrtype: dns.TypeTXT, Class: dns.ClassINET},
				Txt: []string{onionDestination},
			},
			wantOutput: "RESOLVED 1 0 " + onionDestination + "\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := &recordingEngine{responses: map[testQuery]testResponse{
				{name: "testls.bit.", qtype: dns.TypeTLSA}: {
					answer: []dns.RR{&dns.TLSA{
						Hdr: dns.RR_Header{Name: "testls.bit.", Rrtype: dns.TypeTLSA, Class: dns.ClassINET},
					}},
				},
				tt.second: {answer: []dns.RR{tt.answer}},
			}}
			s := &Server{engine: engine}

			output := captureStdout(t, func() {
				runResolveCommand([]string{"1", "testls.bit", "dummy"}, &tt.cfg, s)
			})

			if output != tt.wantOutput {
				t.Fatalf("unexpected output %q; want %q", output, tt.wantOutput)
			}
			wantQueries := []testQuery{{name: "testls.bit.", qtype: dns.TypeTLSA}, tt.second}
			if !reflect.DeepEqual(engine.queries, wantQueries) {
				t.Fatalf("unexpected queries %v; want %v", engine.queries, wantQueries)
			}
		})
	}
}

func TestTLSFailureDoesNotEmitExtraProp279Response(t *testing.T) {
	const destination = "example.b32.i2p"
	tlsQuery := testQuery{name: "testls.bit.", qtype: dns.TypeTLSA}
	i2pQuery := testQuery{name: "_i2p.testls.bit.", qtype: dns.TypeTXT}
	engine := &recordingEngine{responses: map[testQuery]testResponse{
		tlsQuery: {rcode: dns.RcodeServerFailure},
		i2pQuery: {answer: []dns.RR{&dns.TXT{
			Hdr: dns.RR_Header{Name: i2pQuery.name, Rrtype: dns.TypeTXT, Class: dns.ClassINET},
			Txt: []string{destination},
		}}},
	}}
	s := &Server{engine: engine}

	output := captureStdout(t, func() {
		runResolveCommand([]string{"1", "testls.bit", "dummy"}, &Config{OnlyI2P: true}, s)
	})

	if output != "RESOLVED 1 0 "+destination+"\n" {
		t.Fatalf("unexpected output %q", output)
	}
}
