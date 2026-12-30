package scan

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"syscall"

	"github.com/lib/pq"

	"newzdex/internal/i18n"
	"newzdex/internal/nntp"
)

func groupProblem(err error) bool {
	var status *textproto.Error
	return errors.As(err, &status) && (status.Code == 411 || status.Code == 412 || status.Code/100 == 5 && status.Code != 502)
}

// Explain translates technical errors into hints that people can act on.
func Explain(err error) i18n.Message {
	var status *textproto.Error
	var dns *net.DNSError
	var timeout net.Error
	var unknown x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var database *pq.Error
	switch {
	case errors.Is(err, nntp.ErrNoLookup):
		return i18n.T("problem.no_lookup")
	case errors.As(err, &database) && database.Code.Name() == "disk_full":
		return i18n.T("problem.disk_full")
	case errors.As(err, &database):
		return i18n.T("problem.database", "answer", database.Message)
	case errors.As(err, &status):
		answer := strings.TrimSpace(strconv.Itoa(status.Code) + " " + status.Msg)
		switch status.Code {
		case 480, 481, 482, 381:
			if strings.Contains(strings.ToLower(status.Msg), "connections") {
				return i18n.T("problem.no_connection", "answer", answer) // same code, different reason
			}
			return i18n.T("problem.credentials", "answer", answer)
		case 411:
			return i18n.T("problem.no_group")
		case 400, 502:
			return i18n.T("problem.no_connection", "answer", answer)
		}
		return i18n.T("problem.answer", "answer", answer)
	case errors.As(err, &dns):
		return i18n.T("problem.host", "name", dns.Name)
	case errors.As(err, &unknown), errors.As(err, &hostname):
		return i18n.T("problem.certificate")
	case strings.Contains(err.Error(), "first record does not look like a TLS handshake"):
		return i18n.T("problem.no_tls")
	case errors.Is(err, syscall.ECONNREFUSED):
		return i18n.T("problem.refused")
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return i18n.T("problem.timeout")
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, syscall.ECONNRESET):
		return i18n.T("problem.closed")
	}
	return i18n.From(err)
}
