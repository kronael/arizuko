package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"net"
	"syscall"
)

func checkLoopback() error {
	interfaces, err := net.Interfaces()
	if err != nil {
		return err
	}
	if len(interfaces) != 1 || interfaces[0].Flags&net.FlagLoopback == 0 {
		return errors.New("sandbox must have only loopback")
	}
	loopback := interfaces[0]
	addresses, err := loopback.Addrs()
	if err != nil {
		return err
	}
	for _, addr := range addresses {
		ip, _, err := net.ParseCIDR(addr.String())
		if err != nil || !ip.IsLoopback() {
			return fmt.Errorf("sandbox has non-loopback address %s", addr)
		}
	}
	for _, family := range []int{syscall.AF_INET, syscall.AF_INET6} {
		table, err := syscall.NetlinkRIB(syscall.RTM_GETROUTE, family)
		if err != nil {
			return fmt.Errorf("read sandbox routes: %w", err)
		}
		routes, err := syscall.ParseNetlinkMessage(table)
		if err != nil {
			return err
		}
		if err := checkLoopbackRoutes(routes, loopback.Index); err != nil {
			return err
		}
	}
	return nil
}

func checkLoopbackRoutes(routes []syscall.NetlinkMessage, loopback int) error {
	for _, route := range routes {
		if route.Header.Type == syscall.NLMSG_DONE {
			continue
		}
		if route.Header.Type != syscall.RTM_NEWROUTE || len(route.Data) < syscall.SizeofRtMsg {
			return errors.New("invalid sandbox routing table")
		}
		switch route.Data[7] {
		case syscall.RTN_UNREACHABLE, syscall.RTN_BLACKHOLE, syscall.RTN_PROHIBIT, syscall.RTN_THROW:
			continue
		}
		attrs, err := syscall.ParseNetlinkRouteAttr(&route)
		if err != nil {
			return err
		}
		output := 0
		for _, attr := range attrs {
			switch attr.Attr.Type {
			case syscall.RTA_OIF:
				if len(attr.Value) != 4 {
					return errors.New("invalid route interface")
				}
				output = int(binary.NativeEndian.Uint32(attr.Value))
			case syscall.RTA_GATEWAY, syscall.RTA_MULTIPATH, unix.RTA_VIA:
				return errors.New("sandbox has a route via a gateway")
			}
		}
		if output != loopback || route.Data[1] == 0 {
			return errors.New("sandbox has a default or non-loopback route")
		}
	}
	return nil
}
