package gin

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/fabianmerino/sparkplug-go/host/history"
	"github.com/gin-gonic/gin"
)

// HistoryReader is the read side of the metric history.
type HistoryReader interface {
	Query(metricID string, q history.Query) (*history.Series, error)
}

// getMetricHistory returns the samples of a metric between from and to
// (RFC 3339, default: the last hour). With maxPoints (default 1000, max
// 10000) larger ranges are downsampled to min/max/avg buckets.
func (h *Handler) getMetricHistory(c *gin.Context) {
	if h.opts.History == nil {
		errorJSON(c, http.StatusNotFound, "history is disabled")
		return
	}
	id := c.Param("metricID")
	if _, err := h.appService.GetMetricByID(id); err != nil {
		errorJSON(c, http.StatusNotFound, "metric not found")
		return
	}
	to := nowFunc()
	from := to.Add(-time.Hour)
	var err error
	if v := c.Query("to"); v != "" {
		if to, err = time.Parse(time.RFC3339Nano, v); err != nil {
			errorJSON(c, http.StatusBadRequest, "to must be an RFC 3339 time")
			return
		}
		if c.Query("from") == "" {
			from = to.Add(-time.Hour)
		}
	}
	if v := c.Query("from"); v != "" {
		if from, err = time.Parse(time.RFC3339Nano, v); err != nil {
			errorJSON(c, http.StatusBadRequest, "from must be an RFC 3339 time")
			return
		}
	}
	if !from.Before(to) {
		errorJSON(c, http.StatusBadRequest, "from must be before to")
		return
	}
	q := history.Query{From: from, To: to}
	if v := c.Query("maxPoints"); v != "" {
		var n int
		if n, err = strconv.Atoi(v); err != nil || n <= 0 {
			errorJSON(c, http.StatusBadRequest, "maxPoints must be a positive integer")
			return
		}
		q.MaxPoints = n
	}
	csvOut := c.Query("format") == "csv"
	if csvOut && q.MaxPoints == 0 {
		q.MaxPoints = 10000
	}
	series, err := h.opts.History.Query(id, q)
	if err != nil {
		errorJSON(c, http.StatusInternalServerError, err.Error())
		return
	}
	if csvOut {
		writeHistoryCSV(c, series)
		return
	}
	c.JSON(http.StatusOK, series)
}

// writeHistoryCSV exports raw points (time,value,text,gap) or, for a
// downsampled range, buckets (time,min,max,avg,count).
func writeHistoryCSV(c *gin.Context, s *history.Series) {
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="metric-%s.csv"`, s.MetricID))
	w := csv.NewWriter(c.Writer)
	num := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	if s.Downsampled {
		_ = w.Write([]string{"time", "min", "max", "avg", "count"})
		for _, b := range s.Buckets {
			_ = w.Write([]string{b.T.UTC().Format(time.RFC3339Nano), num(b.Min), num(b.Max), num(b.Avg), strconv.Itoa(b.Count)})
		}
	} else {
		_ = w.Write([]string{"time", "value", "text", "gap"})
		for _, p := range s.Points {
			v := ""
			if p.V != nil {
				v = num(*p.V)
			}
			_ = w.Write([]string{p.T.UTC().Format(time.RFC3339Nano), v, p.S, strconv.FormatBool(p.Gap)})
		}
	}
	w.Flush()
}
