package main

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/btcsuite/btcd/rpcclient"
	"github.com/hlandau/buildinfo"
	"github.com/hlandau/xlog"
	"github.com/miekg/dns"
	"gopkg.in/hlandau/easyconfig.v1"
	"gopkg.in/hlandau/madns.v2"

	"github.com/namecoin/ncdns/backend"
	"github.com/namecoin/ncdns/namecoin"
)

var prop279Reader *bufio.Reader

type Server struct {
	cfg Config

	engine       madns.Engine
	namecoinConn *namecoin.Client
}

type Config struct {
	NamecoinRPCUsername   string `default:"" usage:"Namecoin RPC username"`
	NamecoinRPCPassword   string `default:"" usage:"Namecoin RPC password"`
	NamecoinRPCAddress    string `default:"127.0.0.1:8336" usage:"Namecoin RPC server address"`
	NamecoinRPCCookiePath string `default:"" usage:"Namecoin RPC cookie path (used if password is unspecified)"`
	NamecoinRPCTimeout    int    `default:"1500" usage:"Timeout (in milliseconds) for Namecoin RPC requests"`
	CacheMaxEntries       int    `default:"100" usage:"Maximum name cache entries"`
	OnlyOnion             bool   `default:"false" usage:"Only return onion services?"`
	OnlyI2P               bool   `default:"false" usage:"Only return I2P services?"`
	I2PExit               bool   `default:"false" usage:"Support I2P with (onion/IP exit)?"`
}

var ncdnsVersion string

func New(cfg *Config) (*Server, error) {
	ncdnsVersion = buildinfo.VersionSummary("github.com/namecoin/ncdns", "ncdns")

	// Connect to local namecoin core RPC server using HTTP POST mode.
	connCfg := &rpcclient.ConnConfig{
		Host:         cfg.NamecoinRPCAddress,
		User:         cfg.NamecoinRPCUsername,
		Pass:         cfg.NamecoinRPCPassword,
		CookiePath:   cfg.NamecoinRPCCookiePath,
		HTTPPostMode: true, // Namecoin core only supports HTTP POST mode
		DisableTLS:   true, // Namecoin core does not provide TLS by default
	}

	// Notice the notification parameter is nil since notifications are
	// not supported in HTTP POST mode.
	client, err := namecoin.New(connCfg, nil)
	if err != nil {
		return nil, err
	}

	s := &Server{
		cfg:          *cfg,
		namecoinConn: client,
	}

	b, err := backend.New(&backend.Config{
		NamecoinConn:         s.namecoinConn,
		NamecoinTimeout:      cfg.NamecoinRPCTimeout,
		CacheMaxEntries:      cfg.CacheMaxEntries,
		SelfIP:               "127.127.127.127",
		Hostmaster:           "",
		CanonicalNameservers: []string{},
		VanityIPs:            []net.IP{},
	})
	if err != nil {
		return nil, err
	}

	ecfg := &madns.EngineConfig{
		Backend:       b,
		VersionString: ncdnsVersion,
	}

	s.engine, err = madns.NewEngine(ecfg)
	if err != nil {
		return nil, err
	}

	return s, nil
}

func createReqMsg(qname string, qtype uint16, streamID string) *dns.Msg {
	m := &dns.Msg{
		MsgHdr: dns.MsgHdr{
			Authoritative:     true,
			AuthenticatedData: false,
			CheckingDisabled:  false,
			RecursionDesired:  true,
			Opcode:            dns.OpcodeQuery,
		},
		Question: make([]dns.Question, 1),
	}
	m.Question[0] = dns.Question{Name: dns.Fqdn(qname), Qtype: qtype, Qclass: dns.ClassINET}

	// Pass EDNS0 stream isolation to madns, which will pass it onto ncdns
	o := &dns.OPT{
		Hdr: dns.RR_Header{
			Name:   ".",
			Rrtype: dns.TypeOPT,
		},
	}
	e := new(dns.EDNS0_LOCAL)
	e.Code = madns.EDNS0STREAMISOLATION
	e.Data = []byte(streamID)
	o.Option = append(o.Option, e)
	m.Extra = append(m.Extra, o)

	m.Id = dns.Id()

	return m
}

type prop279Status int

const (
	StatusSuccess     prop279Status = 0
	StatusGenericFail prop279Status = 1
	StatusNotInZone   prop279Status = 2
	StatusNxDomain    prop279Status = 3
	StatusTimeout     prop279Status = 4
)

type prop279ResponseWriter struct {
	queryID    int
	parseOnion bool
	parseI2P   bool
	result     *prop279Status
}

// prop279TLSResponseWriter discards DNS answers from the auxiliary TLSA
// lookup. Prop279 has no way to pass TLSA records to its client, but ncdns
// still needs to process them so its supported certificate-store hooks run.
type prop279TLSResponseWriter struct {
	prop279ResponseWriter
}

func (rw *prop279TLSResponseWriter) WriteMsg(res *dns.Msg) error {
	return nil
}

func (rw *prop279ResponseWriter) LocalAddr() net.Addr {
	addr, _ := net.ResolveIPAddr("ip", "127.0.0.1")

	return addr
}

func (rw *prop279ResponseWriter) RemoteAddr() net.Addr {
	addr, _ := net.ResolveIPAddr("ip", "127.0.0.1")

	return addr
}

func (rw *prop279ResponseWriter) WriteMsg(res *dns.Msg) error {
	switch res.MsgHdr.Rcode {
	case dns.RcodeNameError:
		*rw.result = StatusNxDomain
	case dns.RcodeRefused:
		*rw.result = StatusNotInZone
	case dns.RcodeSuccess:
		if rw.parseOnion {
			for _, answer := range res.Answer {
				answerTXT, ok := answer.(*dns.TXT)
				if ok {
					onion := answerTXT.Txt[0]

					_, isDomainName := dns.IsDomainName(onion)
					if !isDomainName {
						continue
					}

					if !strings.HasSuffix(onion, ".onion") {
						continue
					}

					*rw.result = StatusSuccess
					fmt.Printf("RESOLVED %d %d %s\n", rw.queryID, *rw.result, onion)

					return nil
				}
			}
		} else if rw.parseI2P {
			for _, answer := range res.Answer {
				answerTXT, ok := answer.(*dns.TXT)
				if ok {
					b32 := answerTXT.Txt[0]

					_, isDomainName := dns.IsDomainName(b32)
					if !isDomainName {
						continue
					}

					if !strings.HasSuffix(b32, ".b32.i2p") {
						continue
					}

					*rw.result = StatusSuccess
					fmt.Printf("RESOLVED %d %d %s\n", rw.queryID, *rw.result, b32)

					return nil
				}
			}
		} else {
			for _, answer := range res.Answer {
				answerA, ok := answer.(*dns.A)
				if ok {
					*rw.result = StatusSuccess
					fmt.Printf("RESOLVED %d %d %s\n", rw.queryID, *rw.result, answerA.A.String())

					return nil
				}
			}

			for _, answer := range res.Answer {
				answerAAAA, ok := answer.(*dns.AAAA)
				if ok {
					*rw.result = StatusSuccess
					fmt.Printf("RESOLVED %d %d %s\n", rw.queryID, *rw.result, answerAAAA.AAAA.String())

					return nil
				}
			}

			for _, answer := range res.Answer {
				answerCNAME, ok := answer.(*dns.CNAME)
				if !ok {
					continue
				}

				target := answerCNAME.Target

				if !dns.IsFqdn(target) {
					continue
				}
				target = strings.TrimSuffix(target, ".")

				*rw.result = StatusSuccess
				fmt.Printf("RESOLVED %d %d %s\n", rw.queryID, *rw.result, target)

				return nil
			}
		}

		*rw.result = StatusNxDomain
	default:
		*rw.result = StatusGenericFail
		fmt.Printf("RESOLVED %d %d %s\n", rw.queryID, *rw.result, "\"Server failure\"")
	}

	return nil
}

func (rw *prop279ResponseWriter) Write(rawMsg []byte) (int, error) {
	return 0, fmt.Errorf("Unimplemented")
}

func (rw *prop279ResponseWriter) Close() error {
	return nil
}

func (rw *prop279ResponseWriter) TsigStatus() error {
	return nil
}

func (rw *prop279ResponseWriter) TsigTimersOnly(t bool) {
}

func (rw *prop279ResponseWriter) Hijack() {
}

func (s *Server) doResolve(queryID int, qname string, qtype uint16, parseOnion, parseI2P bool, streamID string) prop279Status {
	var result prop279Status

	reqMsg := createReqMsg(qname, qtype, streamID)
	responseWriter := &prop279ResponseWriter{queryID: queryID, parseOnion: parseOnion, parseI2P: parseI2P, result: &result}
	s.engine.ServeDNS(responseWriter, reqMsg)

	return result
}

func (s *Server) processTLS(qname string, streamID string) {
	reqMsg := createReqMsg(qname, dns.TypeTLSA, streamID)
	responseWriter := &prop279TLSResponseWriter{}
	s.engine.ServeDNS(responseWriter, reqMsg)
}

func runResolveCommand(args []string, cfg *Config, s *Server) {
	if len(args) < 2 {
		fmt.Fprintf(os.Stderr, "Not enough arguments to RESOLVE command.\n")

		return
	}

	queryIDStr := args[0]

	queryID, err := strconv.Atoi(queryIDStr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Query ID '%s' was not an integer.\n", queryIDStr)

		return
	}

	name := args[1]
	originalName := name
	onlyDarknet := cfg.OnlyOnion || cfg.OnlyI2P
	allowIP := !onlyDarknet
	allowOnion := cfg.OnlyOnion || cfg.I2PExit
	allowI2P := cfg.OnlyI2P || cfg.I2PExit

	if strings.HasSuffix(name, ".onion") {
		name = strings.TrimSuffix(name, ".onion")
		allowIP = false
		allowI2P = false
	} else if strings.HasSuffix(name, ".i2p") {
		name = strings.TrimSuffix(name, ".i2p")
		allowIP = false
		allowOnion = false
	}

	streamID := ""
	if len(args) >= 3 {
		streamID = args[2]
	}

	if streamID == "" {
		fmt.Fprintf(os.Stderr, "WARNING: Missing stream isolation ID from Prop279 client; stream isolation won't work properly.  Maybe your Prop279 client is outdated?\n")
	}

	// A successful _tor or _i2p lookup otherwise skips the original hostname's
	// address lookup and with it ncdns's TLS processing. Query TLSA explicitly
	// for every resolution so darknet and IP results have the same TLS hooks.
	s.processTLS(name, streamID)

	result := StatusNxDomain

	// If I2P and onion are both allowed, that means we're on an I2P exit.
	// Prefer I2P over onion in this scenario, as I2P is probably faster
	// and probably has less attack surface than combining I2P with Tor.
	if allowI2P {
		if result == StatusNxDomain {
			result = s.doResolve(queryID, "_i2p."+name, dns.TypeTXT, false, true, streamID)
		}
	}

	if allowOnion {
		if result == StatusNxDomain {
			result = s.doResolve(queryID, "_tor."+name, dns.TypeTXT, true, false, streamID)
		}
	}

	if allowIP {
		// Prefer IPv4 over IPv6 to match Tor's behavior.
		// Tor prefers IPv4 because they believe the current IPv6
		// network topology has larger choke points and is therefore
		// cheaper to wiretap.
		if result == StatusNxDomain {
			result = s.doResolve(queryID, name, dns.TypeA, false, false, streamID)
		}

		if result == StatusNxDomain {
			result = s.doResolve(queryID, name, dns.TypeAAAA, false, false, streamID)
		}

		if result == StatusNxDomain {
			result = s.doResolve(queryID, name, dns.TypeCNAME, false, false, streamID)
		}
	}

	if result == StatusNxDomain {
		fmt.Printf("RESOLVED %d %d \"%s is not registered\"\n", queryID, result, originalName)
	}

	if result == StatusNotInZone {
		fmt.Printf("RESOLVED %d %d \"%s is not a Namecoin domain\"\n", queryID, result, originalName)
	}
}

func runCancelCommand(args []string, cfg *Config, s *Server) {
	if len(args) < 1 {
		fmt.Fprintf(os.Stderr, "Not enough arguments to CANCEL command.\n")

		return
	}

	queryIDStr := args[0]

	queryID, err := strconv.Atoi(queryIDStr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Query ID '%s' was not an integer.\n", queryIDStr)

		return
	}

	fmt.Printf("CANCELED %d\n", queryID)
}

func runCommand(words []string, cfg *Config, s *Server) {
	if len(words) < 1 {
		return
	}

	if words[0] == "RESOLVE" {
		runResolveCommand(words[1:], cfg, s)
	} else if words[0] == "CANCEL" {
		runCancelCommand(words[1:], cfg, s)
	}
}

func main() {
	cfg := &Config{}

	config := easyconfig.Configurator{
		ProgramName: "ncprop279",
	}
	config.ParseFatal(cfg)

	exclusiveCount := 0
	if cfg.OnlyOnion {
		exclusiveCount++
	}
	if cfg.OnlyI2P {
		exclusiveCount++
	}
	if cfg.I2PExit {
		exclusiveCount++
	}
	if exclusiveCount > 1 {
		fmt.Fprintf(os.Stderr, "OnlyOnion, OnlyI2P, and I2PExit are mutually exclusive\n")
		os.Exit(3)
	}

	// Avoid verbose logging that might leak private data
	// (Copied from dexlogconfig)
	sev := xlog.SevWarn
	xlog.Root.SetSeverity(sev)

	err := xlog.VisitSites(func(s xlog.Site) error {
		s.SetSeverity(sev)

		return nil
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Couldn't set xlog severity: %s\n", err)
		os.Exit(3)
	}

	s, err := New(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Couldn't create server: %s\n", err)
		os.Exit(3)
	}

	prop279Reader = bufio.NewReader(os.Stdin)

	fmt.Println("INIT 1 0")

	for {
		// Prop279 Sec. 2.9.1 (2016 Oct 04) specifies LF as the line
		// ending, even on OS's where CRLF is typical.
		line, err := prop279Reader.ReadString('\n')
		if err != nil {
			fmt.Fprintf(os.Stderr, "Couldn't read stdin: %s\n", err)
			os.Exit(3)
		}

		words := strings.Fields(line)

		runCommand(words, cfg, s)
	}
}
