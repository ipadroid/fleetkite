package util

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
)

func sshSOCKSTarget(stream io.ReadWriter) (string, error) {
	var header [4]byte
	if _, err := io.ReadFull(stream, header[:2]); err != nil {
		return "", err
	}
	if header[0] != 5 {
		return "", errors.New("expected SOCKS5")
	}
	methods := make([]byte, int(header[1]))
	if _, err := io.ReadFull(stream, methods); err != nil {
		return "", err
	}
	if !slices.Contains(methods, byte(0)) {
		_, _ = stream.Write([]byte{5, 255})
		return "", errors.New("SOCKS5 client did not offer no-auth")
	}
	if _, err := stream.Write([]byte{5, 0}); err != nil {
		return "", err
	}
	if _, err := io.ReadFull(stream, header[:]); err != nil {
		return "", err
	}
	if header[0] != 5 || header[1] != 1 || header[2] != 0 {
		_ = sshSOCKSReply(stream, 7)
		return "", errors.New("only SOCKS5 CONNECT is supported")
	}
	var size int
	switch header[3] {
	case 1:
		size = net.IPv4len
	case 4:
		size = net.IPv6len
	case 3:
		var length [1]byte
		if _, err := io.ReadFull(stream, length[:]); err != nil {
			return "", err
		}
		size = int(length[0])
	default:
		_ = sshSOCKSReply(stream, 8)
		return "", errors.New("unsupported SOCKS5 address type")
	}
	address := make([]byte, size+2)
	if _, err := io.ReadFull(stream, address); err != nil {
		return "", err
	}
	host := string(address[:size])
	if header[3] != 3 {
		host = net.IP(address[:size]).String()
	}
	port := binary.BigEndian.Uint16(address[size:])
	if host == "" || strings.ContainsAny(host, "\x00\r\n") || port == 0 {
		_ = sshSOCKSReply(stream, 8)
		return "", errors.New("invalid SOCKS5 target")
	}
	return net.JoinHostPort(host, strconv.Itoa(int(port))), nil
}

func sshSOCKSReply(stream io.Writer, status byte) error {
	_, err := stream.Write([]byte{5, status, 0, 1, 0, 0, 0, 0, 0, 0})
	return err
}
