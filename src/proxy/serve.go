package proxy

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"time"
)

var startTime time.Time

func init() {
	startTime = time.Now()
}

func (p *ForwardProxyCluster) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method == http.MethodConnect {
		// HTTPS
		p.proxyHttpsConnect(w, req)
	} else {
		// HTTP
		if req.URL.Scheme == "" {
			// When the client connects using the server as a web server.
			remoteAddr, _, _ := net.SplitHostPort(req.RemoteAddr)
			defer log.Infof(`%s -- %s`, remoteAddr, req.URL.Path)
			if req.URL.Path == "/" {
				rand.New(rand.NewSource(time.Now().Unix()))
				fmt.Fprint(w, "proxy-loadbalancer <https://git.evulid.cc/cyberes/proxy-loadbalancer>\nSee /json for status info.\n\n\n\n"+retardation[rand.Intn(len(retardation))])
				return
			} else if req.URL.Path == "/json" {
				// Having issues with the proxy just locking up. Print statements are for debugging.
				// Think it's due to locks getting stuck.

				//fmt.Println("--> Getting lock...")

				// Copy all data while holding lock briefly
				p.mu.RLock()

				//fmt.Println("--> Got lock")

				// Copy all the data we need
				uptime := int(math.Round(time.Since(startTime).Seconds()))
				online := p.BalancerOnline && p.BalancerReady.GetCount() == 0
				refreshInProgress := p.refreshInProgress
				totalOnline := len(p.ourOnlineProxies) + len(p.thirdpartyOnlineProxies)

				ourOnlineProxies := make([]string, len(p.ourOnlineProxies))
				copy(ourOnlineProxies, p.ourOnlineProxies)

				ourOfflineProxies := make([]string, len(p.ourOfflineProxies))
				copy(ourOfflineProxies, p.ourOfflineProxies)

				thirdpartyOnlineProxies := make([]string, len(p.thirdpartyOnlineProxies))
				copy(thirdpartyOnlineProxies, p.thirdpartyOnlineProxies)

				thirdpartyBrokenProxies := make([]string, len(p.thirdpartyBrokenProxies))
				copy(thirdpartyBrokenProxies, p.thirdpartyBrokenProxies)

				thirdpartyOfflineProxies := make([]string, len(p.thirdpartyOfflineProxies))
				copy(thirdpartyOfflineProxies, p.thirdpartyOfflineProxies)

				p.mu.RUnlock()

				//fmt.Println("--> Released lock")

				response := map[string]interface{}{
					"uptime":            uptime,
					"online":            online,
					"refreshInProgress": refreshInProgress,
					"proxies": map[string]interface{}{
						"totalOnline": totalOnline,
						"ours": map[string]interface{}{
							"online":  removeCredentials(ourOnlineProxies),
							"offline": removeCredentials(ourOfflineProxies),
						},
						"thirdParty": map[string]interface{}{
							"online":  removeCredentials(thirdpartyOnlineProxies),
							"broken":  removeCredentials(thirdpartyBrokenProxies),
							"offline": removeCredentials(thirdpartyOfflineProxies),
						},
					},
				}

				jsonResponse, err := json.MarshalIndent(response, "", "  ")
				if err != nil {
					log.Errorln(err)
					http.Error(w, "Failed to send JSON", http.StatusInternalServerError)
					return
				}
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("Content-Type", "application/json")
				w.Write(jsonResponse)
				return
			} else {
				http.Error(w, "Path not found", http.StatusNotFound)
				return
			}
		} else {
			// When the client connects using the server as a proxy.
			p.proxyHttpConnect(w, req)
		}
	}
}

func removeCredentials(proxyURLs []string) []string {
	var newURLs []string
	for _, proxyURL := range proxyURLs {
		u, err := url.Parse(proxyURL)
		if err != nil {
			// Skip if invalid.
			continue
		}
		u.User = nil
		newURLs = append(newURLs, u.String())
	}
	if len(newURLs) == 0 {
		newURLs = make([]string, 0)
	}
	return newURLs
}
