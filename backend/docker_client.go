package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const dockerAPIVersion = "v1.41"

type HTTPError struct {
	Status  int
	Message string
}

func (e *HTTPError) Error() string { return e.Message }

type HTTPClient struct{ client *http.Client }

func NewHTTPClient() *HTTPClient {
	return NewHTTPClientWithProxy(http.ProxyFromEnvironment)
}

func NewHTTPClientWithProxy(proxyFn func(*http.Request) (*url.URL, error)) *HTTPClient {
	if proxyFn == nil {
		proxyFn = http.ProxyFromEnvironment
	}
	tr := &http.Transport{
		Proxy:               proxyFn,
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     90 * time.Second,
	}
	return &HTTPClient{client: &http.Client{Timeout: 30 * time.Second, Transport: tr}}
}

func (c *HTTPClient) Do(req *http.Request) (*http.Response, error) { return c.client.Do(req) }

type DockerClient struct {
	socketPath string
	baseURL    string
	tcpAddr    string
	client     *http.Client
}

func NewDockerClient() *DockerClient {
	host := strings.TrimSpace(os.Getenv("DOCKER_HOST"))
	socketPath := strings.TrimSpace(os.Getenv("DOCKER_SOCKET"))
	if socketPath == "" {
		socketPath = "/var/run/docker.sock"
	}
	dc := &DockerClient{socketPath: socketPath}
	tr := &http.Transport{}
	if strings.HasPrefix(host, "tcp://") {
		addr := strings.TrimPrefix(host, "tcp://")
		dc.tcpAddr = addr
		dc.baseURL = "http://" + addr
		tr = &http.Transport{}
	} else {
		if strings.HasPrefix(host, "unix://") {
			dc.socketPath = strings.TrimPrefix(host, "unix://")
		}
		sp := dc.socketPath
		tr = &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sp)
			},
		}
		dc.baseURL = "http://docker"
	}
	dc.client = &http.Client{Transport: tr}
	return dc
}

func (d *DockerClient) do(ctx context.Context, method, path string, body any, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, d.baseURL+"/"+dockerAPIVersion+path, rdr)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return &HTTPError{Status: 500, Message: "Docker daemon unavailable: " + err.Error()}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode >= 400 {
		msg := strings.TrimSpace(string(raw))
		var em map[string]any
		if json.Unmarshal(raw, &em) == nil {
			if s := stringValue(em["message"]); s != "" {
				msg = s
			}
		}
		if msg == "" {
			msg = fmt.Sprintf("Docker API HTTP %d", resp.StatusCode)
		}
		msg = mapDockerMessage(resp.StatusCode, msg)
		return &HTTPError{Status: resp.StatusCode, Message: msg}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return err
		}
	}
	return nil
}

func mapDockerMessage(status int, msg string) string {
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "no such container"):
		return "容器不存在"
	case strings.Contains(lower, "no such image"):
		return "镜像不存在"
	case strings.Contains(lower, "no such network"):
		return "网络不存在"
	case strings.Contains(lower, "no such volume"):
		return "卷不存在"
	}
	return msg
}

func (d *DockerClient) dialRaw(ctx context.Context) (net.Conn, error) {
	var dialer net.Dialer
	if d.tcpAddr != "" {
		return dialer.DialContext(ctx, "tcp", d.tcpAddr)
	}
	return dialer.DialContext(ctx, "unix", d.socketPath)
}

// ExecAttach opens a raw hijacked connection for a TTY exec. The returned
// reader may contain buffered bytes after the HTTP upgrade headers.
func (d *DockerClient) ExecAttach(ctx context.Context, execID string) (net.Conn, *bufio.Reader, error) {
	conn, err := d.dialRaw(ctx)
	if err != nil {
		return nil, nil, &HTTPError{Status: 500, Message: "Docker daemon unavailable: " + err.Error()}
	}
	payload := []byte(`{"Detach":false,"Tty":true}`)
	reqText := fmt.Sprintf("POST /%s/exec/%s/start HTTP/1.1\r\nHost: docker\r\nUser-Agent: DockWer\r\nConnection: Upgrade\r\nUpgrade: tcp\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", dockerAPIVersion, url.PathEscape(execID), len(payload))
	if _, err := conn.Write(append([]byte(reqText), payload...)); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	br := bufio.NewReader(conn)
	req, _ := http.NewRequest("POST", "http://docker/exec/start", nil)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	if resp.StatusCode != 101 && resp.StatusCode != 200 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = conn.Close()
		msg := strings.TrimSpace(string(raw))
		var em map[string]any
		if json.Unmarshal(raw, &em) == nil {
			if s := stringValue(em["message"]); s != "" {
				msg = s
			}
		}
		if msg == "" {
			msg = fmt.Sprintf("exec attach HTTP %d", resp.StatusCode)
		}
		return nil, nil, &HTTPError{Status: resp.StatusCode, Message: msg}
	}
	return conn, br, nil
}

type PortBinding struct {
	IP          string `json:"IP,omitempty"`
	PrivatePort int    `json:"PrivatePort,omitempty"`
	PublicPort  int    `json:"PublicPort,omitempty"`
	Type        string `json:"Type,omitempty"`
}

type RawContainer struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	ImageID string            `json:"ImageID"`
	Command string            `json:"Command"`
	Created int64             `json:"Created"`
	Ports   []PortBinding     `json:"Ports"`
	Labels  map[string]string `json:"Labels"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
}

func (d *DockerClient) ListContainersRaw(ctx context.Context, all bool) ([]RawContainer, error) {
	path := "/containers/json?all=false"
	if all {
		path = "/containers/json?all=true"
	}
	var out []RawContainer
	if err := d.do(ctx, "GET", path, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (d *DockerClient) InspectContainer(ctx context.Context, id string) (map[string]any, error) {
	var out map[string]any
	if err := d.do(ctx, "GET", "/containers/"+url.PathEscape(id)+"/json", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

type StatsResponse struct {
	CPUStats struct {
		CPUUsage struct {
			TotalUsage  uint64   `json:"total_usage"`
			PercpuUsage []uint64 `json:"percpu_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs     uint32 `json:"online_cpus"`
	} `json:"cpu_stats"`
	PreCPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
	} `json:"precpu_stats"`
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
	Networks map[string]struct {
		RxBytes uint64 `json:"rx_bytes"`
		TxBytes uint64 `json:"tx_bytes"`
	} `json:"networks"`
	Network *struct {
		RxBytes uint64 `json:"rx_bytes"`
		TxBytes uint64 `json:"tx_bytes"`
	} `json:"network"`
}

type ContainerMetrics struct {
	ContainerID string  `json:"container_id,omitempty"`
	CPUPercent  float64 `json:"cpu_percent"`
	MemoryLimit uint64  `json:"memory_limit"`
	MemoryUsage uint64  `json:"memory_usage"`
	NetworkRx   uint64  `json:"network_rx"`
	NetworkTx   uint64  `json:"network_tx"`
}

func (d *DockerClient) StatsContainer(ctx context.Context, id string) (ContainerMetrics, error) {
	var st StatsResponse
	if err := d.do(ctx, "GET", "/containers/"+url.PathEscape(id)+"/stats?stream=false", nil, &st); err != nil {
		return ContainerMetrics{}, err
	}
	var cpu float64
	cpuDelta := float64(st.CPUStats.CPUUsage.TotalUsage) - float64(st.PreCPUStats.CPUUsage.TotalUsage)
	sysDelta := float64(st.CPUStats.SystemCPUUsage) - float64(st.PreCPUStats.SystemCPUUsage)
	online := float64(st.CPUStats.OnlineCPUs)
	if online == 0 {
		online = float64(len(st.CPUStats.CPUUsage.PercpuUsage))
	}
	if online == 0 {
		online = 1
	}
	if sysDelta > 0 && cpuDelta > 0 {
		cpu = (cpuDelta / sysDelta) * online * 100
	}
	var rx, tx uint64
	for _, n := range st.Networks {
		rx += n.RxBytes
		tx += n.TxBytes
	}
	if st.Network != nil {
		rx = st.Network.RxBytes
		tx = st.Network.TxBytes
	}
	memUsage := st.MemoryStats.Usage
	cache := st.MemoryStats.Stats["inactive_file"]
	if cache == 0 {
		cache = st.MemoryStats.Stats["total_inactive_file"]
	}
	if cache < memUsage {
		memUsage -= cache
	}
	return ContainerMetrics{
		CPUPercent:  float64(int(cpu*100+0.5)) / 100,
		MemoryLimit: st.MemoryStats.Limit, MemoryUsage: memUsage,
		NetworkRx: rx, NetworkTx: tx,
	}, nil
}

func (d *DockerClient) ContainerAction(ctx context.Context, id, action string) error {
	methods := map[string]string{"start": "start", "stop": "stop", "restart": "restart", "pause": "pause", "unpause": "unpause", "kill": "kill"}
	m, ok := methods[action]
	if !ok {
		return &HTTPError{Status: 400, Message: "不支持的操作: " + action}
	}
	return d.do(ctx, "POST", "/containers/"+url.PathEscape(id)+"/"+m, nil, nil)
}

func (d *DockerClient) RemoveContainer(ctx context.Context, id string, force bool) error {
	q := "?force=false"
	if force {
		q = "?force=true"
	}
	return d.do(ctx, "DELETE", "/containers/"+url.PathEscape(id)+q, nil, nil)
}

func (d *DockerClient) RenameContainer(ctx context.Context, id, newName string) error {
	return d.do(ctx, "POST", "/containers/"+url.PathEscape(id)+"/rename?name="+url.QueryEscape(newName), nil, nil)
}

func (d *DockerClient) UpdateContainer(ctx context.Context, id string, body map[string]any) error {
	return d.do(ctx, "POST", "/containers/"+url.PathEscape(id)+"/update", body, nil)
}

func (d *DockerClient) CreateContainer(ctx context.Context, name string, body map[string]any) (string, error) {
	var res struct {
		ID string `json:"Id"`
	}
	if err := d.do(ctx, "POST", "/containers/create?name="+url.QueryEscape(name), body, &res); err != nil {
		return "", err
	}
	return res.ID, nil
}

func (d *DockerClient) ExecCreate(ctx context.Context, containerID string, cmd []string) (string, error) {
	body := map[string]any{
		"AttachStdin": true, "AttachStdout": true, "AttachStderr": true, "Tty": true, "Cmd": cmd,
	}
	var res struct {
		ID string `json:"Id"`
	}
	if err := d.do(ctx, "POST", "/containers/"+url.PathEscape(containerID)+"/exec", body, &res); err != nil {
		return "", err
	}
	return res.ID, nil
}

func (d *DockerClient) ExecResize(ctx context.Context, execID string, h, w int) error {
	return d.do(ctx, "POST", fmt.Sprintf("/exec/%s/resize?h=%d&w=%d", url.PathEscape(execID), h, w), nil, nil)
}

type ImageSummary struct {
	ID       string   `json:"Id"`
	RepoTags []string `json:"RepoTags"`
	Created  int64    `json:"Created"`
	Size     int64    `json:"Size"`
}

func (d *DockerClient) ListImages(ctx context.Context) ([]ImageSummary, error) {
	var out []ImageSummary
	if err := d.do(ctx, "GET", "/images/json?all=false", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (d *DockerClient) RemoveImage(ctx context.Context, id string, force bool) error {
	q := "?force=false"
	if force {
		q = "?force=true"
	}
	return d.do(ctx, "DELETE", "/images/"+url.PathEscape(id)+q, nil, nil)
}

func (d *DockerClient) PruneImages(ctx context.Context, all bool) ([]map[string]any, uint64, error) {
	filter := "{}"
	if all {
		filter = `{"dangling":["false"]}`
	}
	var res struct {
		ImagesDeleted  []map[string]any `json:"ImagesDeleted"`
		SpaceReclaimed uint64           `json:"SpaceReclaimed"`
	}
	if err := d.do(ctx, "POST", "/images/prune?filters="+url.QueryEscape(filter), nil, &res); err != nil {
		return nil, 0, err
	}
	return res.ImagesDeleted, res.SpaceReclaimed, nil
}

type NetworkContainer struct {
	Name string `json:"Name,omitempty"`
	ID   string `json:"Id,omitempty"`
}

type IPAMConfig struct {
	Subnet  string `json:"Subnet,omitempty"`
	Gateway string `json:"Gateway,omitempty"`
}

type Network struct {
	ID         string `json:"Id"`
	Name       string `json:"Name"`
	Created    string `json:"Created"`
	Scope      string `json:"Scope"`
	Driver     string `json:"Driver"`
	EnableIPv6 bool   `json:"EnableIPv6"`
	IPAM       struct {
		Config []IPAMConfig `json:"Config"`
	} `json:"IPAM"`
	Internal   bool                        `json:"Internal"`
	Attachable bool                        `json:"Attachable"`
	Labels     map[string]string           `json:"Labels"`
	Options    map[string]string           `json:"Options"`
	Containers map[string]NetworkContainer `json:"Containers"`
}

func (d *DockerClient) ListNetworks(ctx context.Context) ([]Network, error) {
	var out []Network
	if err := d.do(ctx, "GET", "/networks", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (d *DockerClient) InspectNetwork(ctx context.Context, id string) (Network, error) {
	var out Network
	err := d.do(ctx, "GET", "/networks/"+url.PathEscape(id), nil, &out)
	return out, err
}

func (d *DockerClient) CreateNetwork(ctx context.Context, body map[string]any) (string, error) {
	var res struct {
		ID string `json:"Id"`
	}
	if err := d.do(ctx, "POST", "/networks/create", body, &res); err != nil {
		return "", err
	}
	return res.ID, nil
}

func (d *DockerClient) RemoveNetwork(ctx context.Context, id string) error {
	return d.do(ctx, "DELETE", "/networks/"+url.PathEscape(id), nil, nil)
}

func (d *DockerClient) ConnectNetwork(ctx context.Context, networkID, containerID string, endpointConfig map[string]any) error {
	body := map[string]any{"Container": containerID}
	if len(endpointConfig) > 0 {
		body["EndpointConfig"] = endpointConfig
	}
	return d.do(ctx, "POST", "/networks/"+url.PathEscape(networkID)+"/connect", body, nil)
}

type Volume struct {
	CreatedAt  string            `json:"CreatedAt"`
	Driver     string            `json:"Driver"`
	Labels     map[string]string `json:"Labels"`
	Mountpoint string            `json:"Mountpoint"`
	Name       string            `json:"Name"`
	Options    map[string]string `json:"Options"`
	Scope      string            `json:"Scope"`
}

func (d *DockerClient) ListVolumes(ctx context.Context) ([]Volume, error) {
	var res struct {
		Volumes []Volume `json:"Volumes"`
	}
	if err := d.do(ctx, "GET", "/volumes", nil, &res); err != nil {
		return nil, err
	}
	return res.Volumes, nil
}

func (d *DockerClient) InspectVolume(ctx context.Context, name string) (Volume, error) {
	var out Volume
	err := d.do(ctx, "GET", "/volumes/"+url.PathEscape(name), nil, &out)
	return out, err
}

func (d *DockerClient) CreateVolume(ctx context.Context, body map[string]any) (Volume, error) {
	var out Volume
	err := d.do(ctx, "POST", "/volumes/create", body, &out)
	return out, err
}

func (d *DockerClient) RemoveVolume(ctx context.Context, name string, force bool) error {
	q := "?force=false"
	if force {
		q = "?force=true"
	}
	return d.do(ctx, "DELETE", "/volumes/"+url.PathEscape(name)+q, nil, nil)
}

func (d *DockerClient) PruneVolumes(ctx context.Context) ([]string, uint64, error) {
	var res struct {
		VolumesDeleted []string `json:"VolumesDeleted"`
		SpaceReclaimed uint64   `json:"SpaceReclaimed"`
	}
	_ = d.do(ctx, "POST", "/volumes/prune?filters="+url.QueryEscape(`{"all":["true"]}`), nil, &res)
	if _, err := d.ListVolumes(ctx); err != nil && len(res.VolumesDeleted) == 0 {
		return nil, 0, err
	}
	return res.VolumesDeleted, res.SpaceReclaimed, nil
}
