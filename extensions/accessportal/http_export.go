package accessportal

import (
	"bytes"
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
)

const maxExportEventsLimit = 10000

func (p *PortalHTTP) handleUserUsageExport(c *gin.Context) {
	user, _ := currentUser(c)
	p.exportUsage(c, user.ID)
}

func (p *PortalHTTP) handleAdminUsageExport(c *gin.Context) {
	p.exportUsage(c, "")
}

func (p *PortalHTTP) exportUsage(c *gin.Context, forcedUserID string) {
	format := strings.ToLower(strings.TrimSpace(c.DefaultQuery("format", "csv")))
	if format != "csv" && format != "json" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_format", "message": "format must be csv or json"})
		return
	}

	filter, errFilter := parseUsageFilter(c, forcedUserID)
	if errFilter != nil {
		writeServiceError(c, errFilter)
		return
	}
	filter.Limit = maxExportEventsLimit
	filter.Offset = 0

	events, total, errQuery := p.svc.QueryUsageEvents(c.Request.Context(), filter)
	if errQuery != nil {
		writeServiceError(c, errQuery)
		return
	}

	if format == "json" {
		payload, errMarshal := json.Marshal(gin.H{
			"events": events,
			"total":  total,
		})
		if errMarshal != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal_error", "message": "failed to encode export"})
			return
		}
		c.Header("Content-Disposition", `attachment; filename="usage-export.json"`)
		c.Data(http.StatusOK, "application/json; charset=utf-8", payload)
		return
	}

	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)
	header := []string{
		"request_id",
		"trace_id",
		"token_id",
		"user_id",
		"provider",
		"executor_type",
		"model",
		"alias",
		"stream",
		"failed",
		"status_code",
		"input_tokens",
		"output_tokens",
		"reasoning_tokens",
		"cached_tokens",
		"cache_read_tokens",
		"cache_creation_tokens",
		"total_tokens",
		"latency_ms",
		"ttft_ms",
		"requested_at",
		"local_date",
	}
	if errWrite := writer.Write(header); errWrite != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal_error", "message": "failed to write CSV header"})
		return
	}
	for _, ev := range events {
		row := []string{
			sanitizeCSVCell(ev.RequestID),
			sanitizeCSVCell(ev.TraceID),
			sanitizeCSVCell(ev.TokenID),
			sanitizeCSVCell(ev.UserID),
			sanitizeCSVCell(ev.Provider),
			sanitizeCSVCell(ev.ExecutorType),
			sanitizeCSVCell(ev.Model),
			sanitizeCSVCell(ev.Alias),
			strconv.FormatBool(ev.Stream),
			strconv.FormatBool(ev.Failed),
			strconv.Itoa(ev.StatusCode),
			strconv.FormatInt(ev.InputTokens, 10),
			strconv.FormatInt(ev.OutputTokens, 10),
			strconv.FormatInt(ev.ReasoningTokens, 10),
			strconv.FormatInt(ev.CachedTokens, 10),
			strconv.FormatInt(ev.CacheReadTokens, 10),
			strconv.FormatInt(ev.CacheCreationTokens, 10),
			strconv.FormatInt(ev.TotalTokens, 10),
			strconv.FormatInt(ev.LatencyMs, 10),
			strconv.FormatInt(ev.TTFTMs, 10),
			sanitizeCSVCell(ev.RequestedAt.UTC().Format(time.RFC3339)),
			sanitizeCSVCell(ev.LocalDate),
		}
		if errRow := writer.Write(row); errRow != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal_error", "message": "failed to write CSV row"})
			return
		}
	}
	writer.Flush()
	if errFlush := writer.Error(); errFlush != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal_error", "message": "failed to flush CSV export"})
		return
	}

	c.Header("Content-Disposition", `attachment; filename="usage-export.csv"`)
	c.Data(http.StatusOK, "text/csv; charset=utf-8", buf.Bytes())
}

func sanitizeCSVCell(raw string) string {
	clean := strings.ToValidUTF8(raw, "")
	if clean == "" {
		return ""
	}
	switch clean[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + clean
	default:
		return clean
	}
}
