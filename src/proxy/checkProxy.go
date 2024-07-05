package proxy

import (
	"errors"
	"fmt"
	"io"
	"main/config"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

func sendRequestThroughProxy(pxy string, targetURL string) (string, error) {
	proxyUser, proxyPass, _, parsedProxyUrl, err := splitProxyURL(pxy)
	if err != nil {
		return "", err
	}

	if proxyUser != "" && proxyPass != "" {
		parsedProxyUrl.User = url.UserPassword(proxyUser, proxyPass)
	}

	if !config.GetConfig().ProxyCheckImpersonateChrome {
		transport := &http.Transport{
			Proxy: http.ProxyURL(parsedProxyUrl),
		}
		client := &http.Client{
			Transport: transport,
			Timeout:   config.GetConfig().ProxyConnectTimeout,
		}

		req, err := http.NewRequest("GET", targetURL, nil)
		if err != nil {
			return "", err
		}

		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
		req.Header.Set("Priority", "u=0, i")
		req.Header.Set("Sec-Ch-Ua", `Chromium";v="116", "Not)A;Brand";v="24", "Google Chrome";v="116"`)
		req.Header.Set("Sec-Ch-Ua-Mobile", "?0")
		req.Header.Set("Sec-Ch-Ua-Platform", `"Windows"`)
		req.Header.Set("Sec-Fetch-Dest", "document")
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		req.Header.Set("Sec-Fetch-Site", "none")
		req.Header.Set("Sec-Fetch-User", "?1")
		req.Header.Set("Upgrade-Insecure-Requests", "1")
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/116.0.0.0 Safari/537.36")

		resp, err := client.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			bodyBytes, err := io.ReadAll(resp.Body)
			if err != nil {
				return "", err
			}
			return string(bodyBytes), nil
		}
		return "", fmt.Errorf("bad response code %d", resp.StatusCode)
	} else {
		tmpfile, err := os.CreateTemp("", "response")
		if err != nil {
			log.Fatal(err)
		}
		defer os.Remove(tmpfile.Name()) // clean up

		cmd := exec.Command(
			config.GetConfig().ProxyCheckImpersonateChromeBinary,
			"--proxy",
			parsedProxyUrl.String(),
			"-o",
			tmpfile.Name(),
			"-w",
			"%{http_code}",
			"--ciphers",
			"TLS_AES_128_GCM_SHA256,TLS_AES_256_GCM_SHA384,TLS_CHACHA20_POLY1305_SHA256,ECDHE-ECDSA-AES128-GCM-SHA256,ECDHE-RSA-AES128-GCM-SHA256,ECDHE-ECDSA-AES256-GCM-SHA384,ECDHE-RSA-AES256-GCM-SHA384,ECDHE-ECDSA-CHACHA20-POLY1305,ECDHE-RSA-CHACHA20-POLY1305,ECDHE-RSA-AES128-SHA,ECDHE-RSA-AES256-SHA,AES128-GCM-SHA256,AES256-GCM-SHA384,AES128-SHA,AES256-SHA",
			"-H",
			`sec-ch-ua: "Chromium";v="116", "Not)A;Brand";v="24", "Google Chrome";v="116"`,
			"-H",
			`sec-ch-ua-mobile: ?0`,
			"-H",
			`sec-ch-ua-platform: "Windows"`,
			"-H",
			`Upgrade-Insecure-Requests: 1`,
			"-H",
			`User-Agent: Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/116.0.0.0 Safari/537.36`,
			"-H",
			`Accept: text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7`,
			"-H",
			`Sec-Fetch-Site: none`,
			"-H",
			`Sec-Fetch-Mode: navigate`,
			"-H",
			`Sec-Fetch-User: ?1`,
			"-H",
			`Sec-Fetch-Dest: document`,
			"-H",
			`Accept-Encoding: gzip, deflate, br`,
			"-H",
			`Accept-Language: en-US,en;q=0.9`,
			"--http2",
			"--http2-no-server-push",
			"--compressed",
			"--tlsv1.2",
			"--alps",
			"--tls-permute-extensions",
			"--cert-compression",
			"brotli",
			targetURL,
		)

		output, err := cmd.Output()
		if err != nil {
			var exitError *exec.ExitError
			if errors.As(err, &exitError) {
				return "", fmt.Errorf("command exited with code %d: %s", exitError.ExitCode(), exitError.Stderr)
			}
			return "", err
		}

		outputStr := strings.TrimSpace(string(output))
		match, _ := regexp.MatchString(`^\d{3}$`, outputStr)
		if !match {
			return "", fmt.Errorf("unexpected output from curl command: %s", outputStr)
		}

		statusCode, err := strconv.Atoi(outputStr)
		if err != nil {
			return "", err
		}

		if statusCode != http.StatusOK {
			return "", fmt.Errorf("bad response code %d", statusCode)
		}

		body, err := os.ReadFile(tmpfile.Name())
		if err != nil {
			return "", err
		}

		return string(body), nil
	}
}
