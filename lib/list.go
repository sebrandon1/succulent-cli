package lib

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/net/html"
)

var infoplanLinkRegex = regexp.MustCompile(`/infoplan/([a-zA-Z0-9_-]+)`)

// MaxListConcurrency caps the number of environment info fetches in flight at
// once. The service runs behind a small pool of web workers, so a larger burst
// can exhaust it and stall the site for everyone.
const MaxListConcurrency = 10

func (c *Client) ListEnvironments(ctx context.Context) ([]EnvironmentInfo, error) {
	resp, err := c.getRaw(ctx, c.endpointURL(endpointRoot))
	if err != nil {
		return nil, fmt.Errorf("failed to fetch environment list: %w", err)
	}
	defer resp.Body.Close()

	data, err := readLimited(resp.Body, MaxResponseSize)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch environment list: %w", err)
	}

	return parseEnvironmentList(bytes.NewReader(data))
}

func validateListConcurrency(concurrency int) error {
	if concurrency < 1 || concurrency > MaxListConcurrency {
		return fmt.Errorf("concurrency must be between 1 and %d, got %d", MaxListConcurrency, concurrency)
	}

	return nil
}

func (c *Client) ListEnvironmentsWithInfo(ctx context.Context, concurrency int, cache *Cache, w io.Writer) ([]EnvironmentDetail, error) {
	if err := validateListConcurrency(concurrency); err != nil {
		return nil, err
	}

	envs, err := c.ListEnvironments(ctx)
	if err != nil {
		return nil, err
	}

	return c.ListEnvironmentsWithInfoFor(ctx, envs, concurrency, cache, w)
}

// ListEnvironmentsWithInfoFor fetches infoplan details for the given
// environments. Callers that already have the environment list (for example,
// after filtering by name or group) use this to avoid re-fetching the main
// page and to keep the progress total scoped to the filtered set.
func (c *Client) ListEnvironmentsWithInfoFor(ctx context.Context, envs []EnvironmentInfo, concurrency int, cache *Cache, w io.Writer) ([]EnvironmentDetail, error) {
	if err := validateListConcurrency(concurrency); err != nil {
		return nil, err
	}

	total := len(envs)
	var completed atomic.Int32
	details := make([]EnvironmentDetail, total)
	sem := make(chan struct{}, concurrency)
	fetchedInfos := make([]*ClusterInfo, total)

	var wg sync.WaitGroup
	var progressMu sync.Mutex

	for i, env := range envs {
		details[i] = EnvironmentDetail{
			Name:   env.Name,
			Group:  env.Group,
			Status: "empty",
		}

		if cache != nil {
			if cached, ok := cache.GetInfo(env.Name); ok {
				// Match the fresh path: an environment with no nodes stays
				// "empty" and does not inherit owner/IP fields.
				if len(cached.Nodes) > 0 {
					fillDetail(&details[i], cached)
				}
				fetchedInfos[i] = cached
				completed.Add(1)

				continue
			}
		}

		wg.Add(1)

		go func(idx int, envName string) {
			defer wg.Done()
			c.fetchListInfo(ctx, idx, envName, total, details, fetchedInfos, &completed, sem, &progressMu, w)
		}(i, env.Name)
	}

	wg.Wait()

	if total > 0 {
		fmt.Fprintln(w)
	}

	if cache != nil {
		toCache := make(map[string]*ClusterInfo)

		for i, info := range fetchedInfos {
			if info != nil {
				toCache[envs[i].Name] = info
			}
		}

		if len(toCache) > 0 {
			cache.SetMultipleInfo(toCache)
		}
	}

	return details, nil
}

func (c *Client) fetchListInfo(ctx context.Context, idx int, envName string, total int, details []EnvironmentDetail, fetchedInfos []*ClusterInfo, completed *atomic.Int32, sem chan struct{}, progressMu *sync.Mutex, w io.Writer) {
	defer func() {
		if rec := recover(); rec != nil {
			c.logger().Error("list worker panicked", "env", envName, "panic", rec)
		}
	}()

	select {
	case <-ctx.Done():
		return
	case sem <- struct{}{}:
	}
	defer func() { <-sem }()

	select {
	case <-ctx.Done():
		return
	default:
	}

	info, infoErr := c.GetInfoPlan(ctx, envName)

	writeListProgress(progressMu, w, int(completed.Add(1)), total)

	if infoErr != nil {
		return
	}

	fetchedInfos[idx] = info

	if len(info.Nodes) == 0 {
		return
	}

	fillDetail(&details[idx], info)
}

func writeListProgress(mu *sync.Mutex, w io.Writer, done, total int) {
	mu.Lock()
	defer mu.Unlock()
	fmt.Fprintf(w, "\r  Fetching environment info... %d/%d", done, total)
}

func fillDetail(d *EnvironmentDetail, info *ClusterInfo) {
	if len(info.Nodes) == 0 {
		d.Status = "empty"
		return
	}

	d.InstallerIP = info.InstallerIP
	d.NodeCount = len(info.Nodes)
	d.CreationDate = info.CreationDate

	if info.CreationDate != "" {
		parts := strings.Fields(info.CreationDate)
		if len(parts) >= 3 {
			d.Owner = parts[len(parts)-1]
		}
	}

	nodesUp := 0

	for _, node := range info.Nodes {
		if node.Status == StatusUp {
			nodesUp++
		}
	}

	d.NodesUp = nodesUp

	if nodesUp == d.NodeCount {
		d.Status = "active"
	} else {
		d.Status = "partial"
	}
}

func parseEnvironmentList(r io.Reader) ([]EnvironmentInfo, error) {
	doc, err := html.Parse(r)
	if err != nil {
		return nil, fmt.Errorf("failed to parse HTML: %w", err)
	}

	var envs []EnvironmentInfo
	seen := make(map[string]bool)
	currentGroup := ""

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "th" {
			text := strings.TrimSpace(extractText(n))
			if hasAttr(n, "colspan") && strings.HasPrefix(text, "Hosts ") {
				currentGroup = strings.TrimPrefix(text, "Hosts ")
			}
		}

		if n.Type == html.ElementNode && n.Data == "button" {
			onclick := getAttr(n, "onclick")
			if matches := infoplanLinkRegex.FindStringSubmatch(onclick); len(matches) > 1 {
				name := matches[1]
				if !seen[name] {
					seen[name] = true
					envs = append(envs, EnvironmentInfo{
						Name:  name,
						Group: currentGroup,
					})
				}
			}
		}

		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}

	walk(doc)

	return envs, nil
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}

	return false
}

func getAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}

	return ""
}
