package operation_setting

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

type MonitorSetting struct {
	AutoTestChannelEnabled bool    `json:"auto_test_channel_enabled"`
	AutoTestChannelMinutes float64 `json:"auto_test_channel_minutes"`
	ChannelTestMode        string  `json:"channel_test_mode"`
	ChannelTestConcurrency int     `json:"channel_test_concurrency"`

	// GroupIQRetentionDays is how long finished check results are kept.
	GroupIQRetentionDays int `json:"group_iq_retention_days"`
	// GroupIQGatewayAddress is the public address of this gateway that the
	// detection service calls back. When empty, the system server address is
	// used.
	GroupIQGatewayAddress string `json:"group_iq_gateway_address"`
}

const (
	ChannelTestModeScheduledAll    = "scheduled_all"
	ChannelTestModeAutoBanOnly     = "auto_ban_only"
	ChannelTestModePassiveRecovery = "passive_recovery"

	ChannelTestConcurrencyOptionKey = "monitor_setting.channel_test_concurrency"
	DefaultChannelTestConcurrency   = 1
	MaxChannelTestConcurrency       = 32

	GroupIQDefaultGatewayAddress   = "https://api.oioi.lat"
	GroupIQGatewayAddressOptionKey = "monitor_setting.group_iq_gateway_address"
	GroupIQRetentionDaysOptionKey  = "monitor_setting.group_iq_retention_days"
	DefaultGroupIQRetentionDays    = 30
	MinGroupIQRetentionDays        = 1
	MaxGroupIQRetentionDays        = 365
)

// 默认配置
var monitorSetting = MonitorSetting{
	AutoTestChannelEnabled: false,
	AutoTestChannelMinutes: 10,
	ChannelTestMode:        ChannelTestModeScheduledAll,
	ChannelTestConcurrency: DefaultChannelTestConcurrency,
	GroupIQRetentionDays:   DefaultGroupIQRetentionDays,
	GroupIQGatewayAddress:  GroupIQDefaultGatewayAddress,
}

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("monitor_setting", &monitorSetting)
}

func GetMonitorSetting() *MonitorSetting {
	if os.Getenv("CHANNEL_TEST_FREQUENCY") != "" {
		frequency, err := strconv.Atoi(os.Getenv("CHANNEL_TEST_FREQUENCY"))
		if err == nil && frequency > 0 {
			monitorSetting.AutoTestChannelEnabled = true
			monitorSetting.AutoTestChannelMinutes = float64(frequency)
			monitorSetting.ChannelTestMode = ChannelTestModeScheduledAll
		}
	}
	if enabled, ok := os.LookupEnv("CHANNEL_TEST_ENABLED"); ok {
		parsed, err := strconv.ParseBool(enabled)
		if err == nil {
			monitorSetting.AutoTestChannelEnabled = parsed
		}
	}
	switch monitorSetting.ChannelTestMode {
	case ChannelTestModeAutoBanOnly, ChannelTestModePassiveRecovery:
	default:
		monitorSetting.ChannelTestMode = ChannelTestModeScheduledAll
	}
	monitorSetting.ChannelTestConcurrency = NormalizeChannelTestConcurrency(monitorSetting.ChannelTestConcurrency)
	return &monitorSetting
}

func NormalizeChannelTestConcurrency(concurrency int) int {
	if concurrency < 1 {
		return DefaultChannelTestConcurrency
	}
	if concurrency > MaxChannelTestConcurrency {
		return MaxChannelTestConcurrency
	}
	return concurrency
}

func ValidateChannelTestConcurrency(value string) error {
	concurrency, err := strconv.Atoi(value)
	if err != nil || concurrency < 1 || concurrency > MaxChannelTestConcurrency {
		return fmt.Errorf("channel test concurrency must be between 1 and %d", MaxChannelTestConcurrency)
	}
	return nil
}

func ValidateGroupIQRetentionDays(value string) error {
	days, err := strconv.Atoi(value)
	if err != nil || days < MinGroupIQRetentionDays || days > MaxGroupIQRetentionDays {
		return fmt.Errorf("detection results must be kept between %d and %d days", MinGroupIQRetentionDays, MaxGroupIQRetentionDays)
	}
	return nil
}

// NormalizeGroupIQGatewayAddress accepts the gateway address with or without
// a trailing slash or "/v1" suffix, which is how OpenAI-compatible base URLs
// are usually written. The detection service appends protocol paths itself.
func NormalizeGroupIQGatewayAddress(value string) (string, error) {
	value = strings.TrimRight(strings.TrimSpace(value), "/")
	if strings.HasSuffix(strings.ToLower(value), "/v1") {
		value = strings.TrimRight(value[:len(value)-3], "/")
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("detection gateway address must be an http or https URL without credentials, a query or a fragment")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("detection gateway address must be an http or https URL without credentials, a query or a fragment")
	}
	return value, nil
}

// ValidateGroupIQGatewayAddress accepts an empty value, which means the system
// server address is used.
func ValidateGroupIQGatewayAddress(value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	_, err := NormalizeGroupIQGatewayAddress(value)
	return err
}

// GroupIQGatewayAddress is the address the detection service calls back: the
// detection-specific address when one is set, otherwise the system server
// address. It is "" when neither is configured.
func GroupIQGatewayAddress() string {
	if strings.TrimSpace(monitorSetting.GroupIQGatewayAddress) != "" {
		address, err := NormalizeGroupIQGatewayAddress(monitorSetting.GroupIQGatewayAddress)
		if err == nil {
			return address
		}
	}
	address, err := NormalizeGroupIQGatewayAddress(system_setting.ServerAddress)
	if err != nil {
		return ""
	}
	return address
}
