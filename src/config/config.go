package config

import (
	"errors"
	"fmt"
	"github.com/spf13/viper"
	"os"
	"os/exec"
	"time"
)

// The global, read-only config variable.
var cfg *Config

type Config struct {
	HTTPPort                          string
	IpCheckerURL                      string
	MaxProxyCheckers                  int
	ProxyConnectTimeout               time.Duration
	ProxyPoolOurs                     []string
	ProxyPoolThirdparty               []string
	ThirdpartyTestUrls                []string
	ThirdpartyBypassDomains           []string
	ShuffleProxies                    bool
	BlockedDomains                    []string
	ResolveThrough                    map[string]string
	ProxyCheckInterval                int
	ProxyCheckImpersonateChrome       bool
	ProxyCheckImpersonateChromeBinary string
	ProxyConnectRetries               int
}

func SetConfig(configFile string) (*Config, error) {
	// Only allow the config to be set once.
	if cfg != nil {
		panic("Config has already been set!")
	}

	viper.SetConfigFile(configFile)
	viper.SetDefault("http_port", "5000")
	viper.SetDefault("proxy_checkers", 50)
	viper.SetDefault("proxy_connect_timeout", 60)
	viper.SetDefault("proxy_pool_ours", make([]string, 0))
	viper.SetDefault("proxy_pool_thirdparty", make([]string, 0))
	viper.SetDefault("thirdparty_test_urls", make([]string, 0))
	viper.SetDefault("thirdparty_bypass_domains", make([]string, 0))
	viper.SetDefault("shuffle_proxies", false)
	viper.SetDefault("blocked_domains", make([]string, 0))
	viper.SetDefault("resolve_through", make(map[string]string))
	viper.SetDefault("proxy_check_interval", 60)
	viper.SetDefault("proxy_check_impersonate_chrome", false)
	viper.SetDefault("proxy_check_impersonate_chrome_binary", nil)
	viper.SetDefault("proxy_connect_retries", 3)

	err := viper.ReadInConfig()
	if err != nil {
		return nil, err
	}

	config := &Config{
		HTTPPort:                          viper.GetString("http_port"),
		IpCheckerURL:                      viper.GetString("ip_checker_url"),
		MaxProxyCheckers:                  viper.GetInt("proxy_checkers"),
		ProxyPoolOurs:                     viper.GetStringSlice("proxy_pool_ours"),
		ProxyPoolThirdparty:               viper.GetStringSlice("proxy_pool_thirdparty"),
		ThirdpartyTestUrls:                viper.GetStringSlice("thirdparty_test_urls"),
		ThirdpartyBypassDomains:           viper.GetStringSlice("thirdparty_bypass_domains"),
		ShuffleProxies:                    viper.GetBool("shuffle_proxies"),
		BlockedDomains:                    viper.GetStringSlice("blocked_domains"),
		ResolveThrough:                    viper.GetStringMapString("resolve_through"),
		ProxyCheckInterval:                viper.GetInt("proxy_check_interval"),
		ProxyCheckImpersonateChrome:       viper.GetBool("proxy_check_impersonate_chrome"),
		ProxyCheckImpersonateChromeBinary: viper.GetString("proxy_check_impersonate_chrome_binary"),
		ProxyConnectRetries:               viper.GetInt("proxy_connect_retries"),
	}

	if len(config.ProxyPoolOurs) == 0 && len(config.ProxyPoolThirdparty) == 0 {
		return nil, errors.New("no proxies configured")
	}

	if config.IpCheckerURL == "" {
		return nil, errors.New("ip_checker_url is required")
	}

	timeout := viper.GetInt("proxy_connect_timeout")
	if timeout <= 0 {
		return nil, errors.New("proxy_connect_timeout must be greater than 0")
	}
	config.ProxyConnectTimeout = time.Duration(timeout) * time.Second

	proxyPoolOursErr := validateProxies(config.ProxyPoolOurs)
	if proxyPoolOursErr != nil {
		return nil, proxyPoolOursErr
	}

	proxyPoolThirdpartyErr := validateProxies(config.ProxyPoolThirdparty)
	if proxyPoolThirdpartyErr != nil {
		return nil, proxyPoolThirdpartyErr
	}

	if config.ProxyCheckImpersonateChrome {
		if _, err := os.Stat(config.ProxyCheckImpersonateChromeBinary); os.IsNotExist(err) {
			return nil, errors.New(fmt.Sprintf(`curl-impersonate-chrome binary does not exist: "%s"`, config.ProxyCheckImpersonateChromeBinary))
		}
		cmd := exec.Command(config.ProxyCheckImpersonateChromeBinary, "--help")
		err = cmd.Run()
		if err != nil {
			return nil, errors.New(fmt.Sprintf(`curl-impersonate-chrome binary failed to run: %s`, err))
		}
	}

	if config.ProxyConnectRetries <= 0 {
		return nil, errors.New("proxy_connect_retries must be greater than 0")
	}

	cfg = config
	return config, nil
}

func GetConfig() *Config {
	if cfg == nil {
		panic("Config has not been set!")
	}
	return cfg
}
