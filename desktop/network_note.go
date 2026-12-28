package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/url"
)

// networkNote recognizes wrapped transport failures without displaying request details.
// ponytail: classify typed errors only. Untyped TLS failures get a generic
// connection message until the transport exposes a stable error type.
func networkNote(err error) string {
	if errors.Is(err, errProxyAccess) {
		return errProxyAccess.Error()
	}
	if errors.Is(err, errProxyUnavailable) {
		return errProxyUnavailable.Error()
	}
	if errors.Is(err, errNetworkRoutes) {
		return errNetworkRoutes.Error()
	}
	if dns, ok := errors.AsType[*net.DNSError](err); ok {
		if dns.Timeout() {
			return "DNS не ответил вовремя — проверьте сеть и настройки DNS"
		}
		return "DNS не смог определить адрес сервера — проверьте подключение и настройки DNS"
	}
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return "TLS — не удалось проверить сертификат сервера. Проверьте дату и настройки сети"
	}
	_, unknown := errors.AsType[x509.UnknownAuthorityError](err)
	_, invalid := errors.AsType[x509.CertificateInvalidError](err)
	_, mismatch := errors.AsType[x509.HostnameError](err)
	_, record := errors.AsType[tls.RecordHeaderError](err)
	_, alert := errors.AsType[tls.AlertError](err)
	if unknown || invalid || mismatch || record || alert || errors.Is(err, http.ErrSchemeMismatch) {
		return "Не удалось установить защищенное соединение TLS — проверьте адрес и настройки сети"
	}
	if e, ok := errors.AsType[net.Error](err); errors.Is(err, context.DeadlineExceeded) || (ok && e.Timeout()) {
		return "Сервер не ответил вовремя — проверьте сеть и доступность сервиса"
	}
	if _, ok := errors.AsType[*url.Error](err); ok {
		return "Не удалось подключиться к серверу — проверьте адрес и сеть"
	}
	return ""
}
