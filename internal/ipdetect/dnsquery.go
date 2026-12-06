package ipdetect

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// Wire-format constants for the hand-rolled query layer (RFC 1035).
const (
	// dnsPort is the DNS service port.
	dnsPort = "53"
	// dnsHeaderLen is the fixed DNS message header length (§4.1.1).
	dnsHeaderLen = 12
	// dnsRRFixedLen is the fixed length of an answer RR's type, class,
	// TTL and RDLENGTH fields (§4.1.3); RDLENGTH is its last field.
	dnsRRFixedLen = 10
	// udpReadBufSize bounds a UDP response read; larger answers arrive
	// with TC set and retry over TCP.
	udpReadBufSize = 4096
	// dnsLabelMaxLen bounds a single label (§2.3.4).
	dnsLabelMaxLen = 63
	// dnsTypeTXT with dnsClassCH addresses the CHAOS-class whoami record.
	dnsTypeTXT = 16
	dnsClassCH = 3
)

// dnsQueryTXT sends a DNS TXT query and returns the record content.
func dnsQueryTXT(server, name string) (string, error) {
	id := uint16(time.Now().UnixNano()) //nolint:gosec // DNS query ID, truncation to 16 bits is intentional
	query := buildDNSQuery(id, name)

	// UDP first; fall back to TCP when the response is truncated (TC flag).
	return dnsQueryUDP(server, query, id)
}

// buildDNSQuery builds a DNS query packet (type TXT, class CH).
func buildDNSQuery(id uint16, name string) []byte {
	// Header: ID(2) + Flags(2) + QDCOUNT(2) + ANCOUNT(2) + NSCOUNT(2) + ARCOUNT(2)
	query := make([]byte, 0, dnsHeaderLen+len(name)+2+4)
	query = binary.BigEndian.AppendUint16(query, id)
	query = binary.BigEndian.AppendUint16(query, 0x0100) // RD (recursion desired) flag
	query = binary.BigEndian.AppendUint16(query, 1)      // QDCOUNT
	query = binary.BigEndian.AppendUint16(query, 0)      // ANCOUNT
	query = binary.BigEndian.AppendUint16(query, 0)      // NSCOUNT
	query = binary.BigEndian.AppendUint16(query, 0)      // ARCOUNT

	// Encode the domain name.
	for label := range strings.SplitSeq(name, ".") {
		query = append(query, byte(len(label))) //nolint:gosec // label from constant domain name, always <= dnsLabelMaxLen
		query = append(query, label...)
	}

	// Root terminator + query type TXT and class CH.
	query = append(query, 0)
	query = binary.BigEndian.AppendUint16(query, dnsTypeTXT)
	query = binary.BigEndian.AppendUint16(query, dnsClassCH)

	return query
}

// dnsQueryUDP sends the DNS query over UDP.
func dnsQueryUDP(server string, query []byte, id uint16) (string, error) {
	conn, err := net.DialTimeout("udp", net.JoinHostPort(server, dnsPort), detectTimeout)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = conn.Close()
	}()
	_ = conn.SetDeadline(time.Now().Add(detectTimeout))

	if _, err := conn.Write(query); err != nil {
		return "", err
	}

	buf := make([]byte, udpReadBufSize)
	n, err := conn.Read(buf)
	if err != nil {
		return "", err
	}

	// Retry over TCP when the response is truncated (TC flag).
	if n >= 4 && binary.BigEndian.Uint16(buf[2:4])&0x0200 != 0 {
		return dnsQueryTCP(server, query, id)
	}

	return parseDNSResponse(buf[:n], id)
}

// dnsQueryTCP sends the DNS query over TCP (used when the UDP response
// is truncated).
func dnsQueryTCP(server string, query []byte, id uint16) (string, error) {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(server, dnsPort), detectTimeout)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = conn.Close()
	}()
	_ = conn.SetDeadline(time.Now().Add(detectTimeout))

	// TCP messages carry a 2-byte length prefix.
	msg := make([]byte, 0, len(query)+2)
	msg = binary.BigEndian.AppendUint16(msg, uint16(len(query))) //nolint:gosec // query is a ~40-byte built query, no overflow
	msg = append(msg, query...)
	if _, err := conn.Write(msg); err != nil {
		return "", err
	}

	// Read the 2-byte response length prefix first.
	header := make([]byte, 2)
	if _, err := io.ReadFull(conn, header); err != nil {
		return "", err
	}

	buf := make([]byte, binary.BigEndian.Uint16(header))
	if _, err := io.ReadFull(conn, buf); err != nil {
		return "", err
	}

	return parseDNSResponse(buf, id)
}

// parseDNSResponse parses a DNS response and returns the TXT record
// content.
func parseDNSResponse(resp []byte, id uint16) (string, error) {
	if len(resp) < dnsHeaderLen {
		return "", errors.New("DNS response too short")
	}

	if binary.BigEndian.Uint16(resp[0:2]) != id {
		return "", errors.New("DNS response ID mismatch")
	}

	flags := binary.BigEndian.Uint16(resp[2:4])
	if flags&0x8000 == 0 {
		return "", errors.New("not a DNS response (QR clear, RFC 1035 §4.1.1)")
	}
	if flags&0x000F != 0 {
		return "", fmt.Errorf("DNS response rcode %d (RFC 1035 §4.1.1)", flags&0x000F)
	}

	// Skip the question section.
	offset := skipDNSName(resp, dnsHeaderLen)
	if offset < 0 || offset+4 > len(resp) {
		return "", errors.New("invalid DNS question section")
	}
	offset += 4 // skip Type and Class

	// Parse the answer section.
	anCount := int(binary.BigEndian.Uint16(resp[6:8]))
	var txts []string
	for range anCount {
		offset = skipDNSName(resp, offset)
		if offset < 0 || offset+dnsRRFixedLen > len(resp) {
			return "", errors.New("invalid DNS answer header")
		}

		recordType := binary.BigEndian.Uint16(resp[offset : offset+2])
		rdLength := int(binary.BigEndian.Uint16(resp[offset+8 : offset+dnsRRFixedLen]))
		offset += dnsRRFixedLen
		if offset+rdLength > len(resp) {
			return "", errors.New("invalid DNS answer data")
		}

		if recordType == dnsTypeTXT {
			for i := 0; i < rdLength; {
				length := int(resp[offset+i])
				i++
				if i+length > rdLength {
					return "", errors.New("invalid TXT record data")
				}
				txts = append(txts, string(resp[offset+i:offset+i+length]))
				i += length
			}
		}

		offset += rdLength
	}

	if len(txts) == 0 {
		return "", errors.New("no TXT record found")
	}

	return strings.Join(txts, ""), nil
}

// skipDNSName skips a DNS name, supporting compression pointers.
func skipDNSName(msg []byte, offset int) int {
	for offset < len(msg) {
		length := int(msg[offset])
		if length == 0 {
			return offset + 1
		}
		if length&0xC0 == 0xC0 {
			// Compression pointer occupies 2 bytes.
			return offset + 2
		}
		if length > dnsLabelMaxLen {
			return -1
		}
		offset += 1 + length
	}
	return -1
}
