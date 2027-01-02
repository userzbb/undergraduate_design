package main

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// validateBoardAddress checks a host:port board UDP address.
func validateBoardAddress(addr string) error {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return errors.New("板卡地址不能为空")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("板卡地址格式应为 IP:端口（例如 192.168.7.2:9100）：%v", err)
	}
	if strings.TrimSpace(host) == "" {
		return errors.New("板卡 IP/主机名不能为空")
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return fmt.Errorf("端口号无效：%q（应为 1..65535）", port)
	}
	return nil
}

// monoWarning returns the Chinese warning shown when the source is mono.
func monoWarning(sourceChannels int) string {
	if sourceChannels == 1 {
		return "当前为单声道源：人声提取需要立体声输入（人声提取已禁用）；歌词/字幕等其他功能可正常使用。"
	}
	return ""
}

// decoderLabel describes how a loaded file was decoded for the UI.
func decoderLabel(format, decoder string) string {
	name := strings.ToUpper(format)
	if name == "" {
		name = "音频"
	}
	if decoder == "ffmpeg" {
		return name + " / ffmpeg"
	}
	return name + " / 纯 Go"
}
