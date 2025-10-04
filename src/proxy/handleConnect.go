package proxy

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"main/config"
	"net"
	"net/http"
	"net/url"
	"slices"
	"time"
)

var (
	HeaderThirdpartyIncludeBroken = "Thirdparty-Include-Broken"
	HeaderThirdpartyBypass        = "Thirdparty-Bypass"
)

func logProxyRequest(remoteAddr string, proxyHost string, targetHost string, returnCode *int, proxyConnectMode string, requestStartTime time.Time, errorMsg *string) {
	msg := fmt.Sprintf(`%s -> %s -> %s -> %d -- %s -- %d ms`, remoteAddr, proxyHost, targetHost, *returnCode, proxyConnectMode, time.Since(requestStartTime).Milliseconds())
	if *errorMsg == "" {
		log.Infof(msg)
	} else {
		log.Errorf(`%s -- %s`, msg, *errorMsg)
	}
}

func (p *ForwardProxyCluster) validateRequestAndGetProxy(w http.ResponseWriter, req *http.Request) (string, string, string, string, *url.URL, error) {
	urlHostname := req.URL.Hostname()

	// Check readiness without holding lock
	if p.BalancerReady.GetCount() != 0 {
		errStr := "proxy is not ready"
		http.Error(w, errStr, http.StatusServiceUnavailable)
		return "", "", "", "", nil, errors.New(errStr)
	}

	// Only hold lock for the minimum necessary time
	p.mu.RLock()
	hasProxies := len(p.ourOnlineProxies) > 0 || len(p.thirdpartyOnlineProxies) > 0
	p.mu.RUnlock()

	if !hasProxies {
		errStr := "no valid backends"
		http.Error(w, errStr, http.StatusServiceUnavailable)
		return "", "", "", "", nil, errors.New(errStr)
	}

	if slices.Contains(config.GetConfig().BlockedDomains, urlHostname) {
		errStr := "this domain has been blocked"
		http.Error(w, errStr, http.StatusUnavailableForLegalReasons)
		return "", "", "", "", nil, errors.New(errStr)
	}

	headerIncludeBrokenThirdparty := req.Header.Get(HeaderThirdpartyIncludeBroken) != ""
	req.Header.Del(HeaderThirdpartyIncludeBroken)
	headerBypassThirdparty := req.Header.Get(HeaderThirdpartyBypass) != ""
	req.Header.Del(HeaderThirdpartyBypass)
	if headerBypassThirdparty && headerIncludeBrokenThirdparty {
		errStr := "duplicate options headers detected, rejecting request"
		http.Error(w, errStr, http.StatusBadRequest)
		return "", "", "", "", nil, errors.New(errStr)
	}

	var selectedProxy string

	if val, ok := config.GetConfig().ResolveThrough[urlHostname]; ok {
		selectedProxy = val
	} else {
		if slices.Contains(config.GetConfig().ThirdpartyBypassDomains, urlHostname) {
			selectedProxy = p.getProxyFromOurs()
		} else {
			if headerIncludeBrokenThirdparty {
				selectedProxy = p.getProxyFromAllWithBroken()
			} else if headerBypassThirdparty {
				selectedProxy = p.getProxyFromOurs()
			} else {
				selectedProxy = p.getProxyFromAll()
			}
		}
	}
	if selectedProxy == "" {
		panic("selected proxy was empty!")
	}

	proxyUser, proxyPass, proxyHost, parsedProxyUrl, err := splitProxyURL(selectedProxy)
	if err != nil {
		errStr := "failed to parse downstream proxy assignment"
		http.Error(w, errStr, http.StatusBadRequest)
		return "", "", "", "", nil, errors.New(fmt.Sprintf(`%s: %s`, errStr, err.Error()))
	}

	return selectedProxy, proxyUser, proxyPass, proxyHost, parsedProxyUrl, nil
}

func (p *ForwardProxyCluster) proxyHttpConnect(w http.ResponseWriter, req *http.Request) {
	requestStartTime := time.Now()
	remoteAddr, _, _ := net.SplitHostPort(req.RemoteAddr)
	_, proxyUser, proxyPass, proxyHost, parsedProxyUrl, err := p.validateRequestAndGetProxy(w, req)
	if err != nil {
		if proxyHost == "" {
			proxyHost = "none"
		}
		log.Debugf(`%s -> %s -> %s -- HTTP -- Rejecting request: %s`, remoteAddr, proxyHost, req.Host, err)
		return
	}

	var returnCode *int
	returnCode = new(int)
	*returnCode = -1
	var errorMsg *string
	errorMsg = new(string)
	*errorMsg = ""
	defer logProxyRequest(remoteAddr, proxyHost, req.Host, returnCode, "HTTP", requestStartTime, errorMsg)

	parsedProxyUrl.Scheme = "http"
	if proxyUser != "" && proxyPass != "" {
		parsedProxyUrl.User = url.UserPassword(proxyUser, proxyPass)
	}
	client := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(parsedProxyUrl),
		},
		Timeout: config.GetConfig().ProxyConnectTimeout,
	}

	proxyReq, err := http.NewRequest(req.Method, req.URL.String(), req.Body)
	if err != nil {
		*errorMsg = fmt.Sprintf(`Failed to make %s request to "%s": %s`, req.Method, req.URL.String(), err)
		http.Error(w, "failed to make request to downstream", http.StatusInternalServerError)
		return
	}

	copyHeader(proxyReq.Header, req.Header)
	proxyReq.Header.Set("X-Forwarded-For", req.RemoteAddr)

	for i := 0; i < config.GetConfig().ProxyConnectRetries; i++ { // Retry mechanic
		resp, err := client.Do(proxyReq)
		if err != nil {
			*errorMsg = fmt.Sprintf(`Failed to execute %s request to "%s" - attempt %d/%d - %s`, req.Method, req.URL.String(), i+1, config.GetConfig().ProxyConnectRetries, err)
			if i < config.GetConfig().ProxyConnectRetries-1 {
				continue
			} else {
				http.Error(w, "failed to execute request to downstream", http.StatusServiceUnavailable)
				return
			}
		} else {
			defer resp.Body.Close()
			*returnCode = resp.StatusCode
			copyHeader(w.Header(), resp.Header)
			w.WriteHeader(resp.StatusCode)
			io.Copy(w, resp.Body)
			break
		}
	}
}

func (p *ForwardProxyCluster) proxyHttpsConnect(w http.ResponseWriter, req *http.Request) {
	requestStartTime := time.Now()
	remoteAddr, _, _ := net.SplitHostPort(req.RemoteAddr)
	targetHost, _, _ := net.SplitHostPort(req.Host)
	_, proxyUser, proxyPass, proxyHost, _, err := p.validateRequestAndGetProxy(w, req)
	if err != nil {
		if proxyHost == "" {
			proxyHost = "none"
		}
		log.Debugf(`%s -> %s -> %s -- CONNECT -- Rejecting request: %s`, remoteAddr, proxyHost, targetHost, err)
		return
	}
	var returnCode *int
	returnCode = new(int)
	*returnCode = -1
	var errorMsg *string
	errorMsg = new(string)
	*errorMsg = ""
	defer logProxyRequest(remoteAddr, proxyHost, targetHost, returnCode, "CONNECT", requestStartTime, errorMsg)

	var proxyConn net.Conn
	for i := 0; i < config.GetConfig().ProxyConnectRetries; i++ {
		// Start a connection to the downstream proxy server.
		proxyConn, err = net.DialTimeout("tcp", proxyHost, config.GetConfig().ProxyConnectTimeout)
		if err != nil {
			*errorMsg = fmt.Sprintf(`Failed to dial proxy %s - attempt %d/%d - %s`, proxyHost, i+1, config.GetConfig().ProxyConnectRetries, err)
			if i < config.GetConfig().ProxyConnectRetries-1 {
				continue
			} else {
				http.Error(w, "failed to make request to downstream", http.StatusServiceUnavailable)
				return
			}
		} else {
			break
		}
	}

	// Proxy authentication
	auth := fmt.Sprintf("%s:%s", proxyUser, proxyPass)
	encodedAuth := base64.StdEncoding.EncodeToString([]byte(auth))
	authHeader := "Proxy-Authorization: Basic " + encodedAuth

	// Send a new CONNECT request to the downstream proxy
	_, err = fmt.Fprintf(proxyConn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n%s\r\n\r\n", req.Host, req.Host, authHeader)
	if err != nil {
		return
	}
	resp, err := http.ReadResponse(bufio.NewReader(proxyConn), req)
	if resp == nil {
		*errorMsg = fmt.Sprintf(`Failed to CONNECT to %s using proxy %s: %s`, req.Host, proxyHost, err)
		http.Error(w, "failed to execute request to downstream", http.StatusServiceUnavailable)
		return
	} else if err != nil {
		log.Warnf(`Error while performing CONNECT to %s using proxy %s: %s`, req.Host, proxyHost, err)
	}
	*returnCode = resp.StatusCode

	w.WriteHeader(http.StatusOK)
	hj, ok := w.(http.Hijacker)
	if !ok {
		*errorMsg = fmt.Sprintf(`Failed to forward connection to %s using proxy %s`, req.Host, proxyHost)
		http.Error(w, "failed to forward connection to downstream", http.StatusServiceUnavailable)
		return
	}

	clientConn, _, err := hj.Hijack()
	if err != nil {
		*errorMsg = fmt.Sprintf(`Failed to execute connection forwarding to %s using proxy %s`, req.Host, proxyHost)
		http.Error(w, "failed to execute connection forwarding to downstream", http.StatusServiceUnavailable)
		return
	}

	go tunnelConn(proxyConn, clientConn)
	go tunnelConn(clientConn, proxyConn)
}

func tunnelConn(dst io.WriteCloser, src io.ReadCloser) {
	io.Copy(dst, src)
	dst.Close()
	src.Close()
}

func copyHeader(dst, src http.Header) {
	for k, vv := range src {
		for _, v := range vv {
			dst.Add(k, v)
		}
	}
}
