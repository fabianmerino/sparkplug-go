package gin

import (
	"encoding/base64"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/host/audit"
	"github.com/gin-gonic/gin"
)

var nowFunc = time.Now

const (
	defaultMetricLimit = 500
	maxMetricLimit     = 5000
	// NextCursorHeader carries the cursor of the next page of a list.
	NextCursorHeader = "X-Next-Cursor"
	// TotalCountHeader carries the number of items matching the filters.
	TotalCountHeader = "X-Total-Count"
)

func metricSortKey(m *domain.Metric) string {
	return m.GroupID + "\x00" + m.NodeID + "\x00" + m.DeviceID + "\x00" + m.Name
}

// getMetrics lists metrics sorted by group, node, device and name.
//
// Filters: group, node, device (an empty device= selects node metrics), q
// (case-insensitive substring of the name), quality, writable=true. Paging:
// limit (default 500, max 5000) and cursor, the X-Next-Cursor header of the
// previous page. X-Total-Count is the number of matches. Without filters
// and paging parameters every metric is returned, as before.
func (h *Handler) getMetrics(c *gin.Context) {
	metrics, err := h.appService.GetAllMetrics()
	if err != nil {
		errorJSON(c, http.StatusInternalServerError, err.Error())
		return
	}
	group, node := c.Query("group"), c.Query("node")
	device, hasDevice := c.GetQuery("device")
	q := strings.ToLower(c.Query("q"))
	quality := strings.ToUpper(c.Query("quality"))
	writableOnly := c.Query("writable") == "true"

	filtered := metrics[:0:0]
	for _, m := range metrics {
		switch {
		case group != "" && m.GroupID != group,
			node != "" && m.NodeID != node,
			hasDevice && m.DeviceID != device,
			q != "" && !strings.Contains(strings.ToLower(m.Name), q),
			quality != "" && string(m.Quality) != quality,
			writableOnly && !m.Writable:
			continue
		}
		filtered = append(filtered, m)
	}
	sort.Slice(filtered, func(i, j int) bool { return metricSortKey(filtered[i]) < metricSortKey(filtered[j]) })
	c.Header(TotalCountHeader, strconv.Itoa(len(filtered)))

	_, paged := c.GetQuery("limit")
	cursor := c.Query("cursor")
	if cursor != "" {
		paged = true
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			errorJSON(c, http.StatusBadRequest, "invalid cursor")
			return
		}
		after := string(raw)
		start := sort.Search(len(filtered), func(i int) bool { return metricSortKey(filtered[i]) > after })
		filtered = filtered[start:]
	}
	if paged {
		limit := defaultMetricLimit
		if v := c.Query("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n <= 0 {
				errorJSON(c, http.StatusBadRequest, "limit must be a positive integer")
				return
			}
			limit = min(n, maxMetricLimit)
		}
		if len(filtered) > limit {
			filtered = filtered[:limit]
			c.Header(NextCursorHeader, base64.RawURLEncoding.EncodeToString([]byte(metricSortKey(filtered[limit-1]))))
		}
	}
	c.JSON(http.StatusOK, mapMetricsToResponseDTO(filtered))
}

func countStatus(c *StatusCountDTO, status string) {
	c.Total++
	switch status {
	case "ONLINE":
		c.Online++
	case "OFFLINE":
		c.Offline++
	case "STALE":
		c.Stale++
	}
}

func (h *Handler) getSummary(c *gin.Context) {
	nodes, err := h.appService.GetAllNodes()
	if err != nil {
		errorJSON(c, http.StatusInternalServerError, err.Error())
		return
	}
	devices, err := h.appService.GetAllDevices()
	if err != nil {
		errorJSON(c, http.StatusInternalServerError, err.Error())
		return
	}
	metrics, err := h.appService.GetAllMetrics()
	if err != nil {
		errorJSON(c, http.StatusInternalServerError, err.Error())
		return
	}
	s := SummaryDTO{Groups: []string{}}
	groups := map[string]bool{}
	for _, n := range nodes {
		countStatus(&s.Nodes, string(n.Status))
		if !groups[n.GroupID] {
			groups[n.GroupID] = true
			s.Groups = append(s.Groups, n.GroupID)
		}
	}
	sort.Strings(s.Groups)
	for _, d := range devices {
		countStatus(&s.Devices, string(d.Status))
	}
	for _, m := range metrics {
		s.Metrics.Total++
		switch m.Quality {
		case domain.MetricQualityGood:
			s.Metrics.Good++
		case domain.MetricQualityStale:
			s.Metrics.Stale++
		case domain.MetricQualityBad:
			s.Metrics.Bad++
		}
		if m.Writable {
			s.Metrics.Writable++
		}
	}
	c.JSON(http.StatusOK, s)
}

func (h *Handler) getHost(c *gin.Context) {
	var dto HostDTO
	if h.opts.Host != nil {
		dto = h.opts.Host()
	}
	dto.Title, dto.Version, dto.AuthEnabled = h.opts.Info.Title, h.opts.Info.Version, h.auth != nil
	dto.HistoryEnabled = h.opts.History != nil
	c.JSON(http.StatusOK, dto)
}

// getAudit lists audit entries, newest first. Query: limit (default 100,
// max 1000), before (an entry id, for paging), action (prefix, e.g.
// "command."), user.
func (h *Handler) getAudit(c *gin.Context) {
	if h.audit == nil {
		c.JSON(http.StatusOK, []*audit.Entry{})
		return
	}
	q := audit.Query{ActionPrefix: c.Query("action"), Username: c.Query("user")}
	if v := c.Query("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			errorJSON(c, http.StatusBadRequest, "limit must be a positive integer")
			return
		}
		q.Limit = n
	}
	if v := c.Query("before"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			errorJSON(c, http.StatusBadRequest, "before must be an entry id")
			return
		}
		q.Before = n
	}
	entries, err := h.audit.List(q)
	if err != nil {
		errorJSON(c, http.StatusInternalServerError, err.Error())
		return
	}
	if entries == nil {
		entries = []*audit.Entry{}
	}
	c.JSON(http.StatusOK, entries)
}
