package run

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"wslbridge/internal/msg"
)

// CurrentUsage reads the signed-in account's current-period model usage.
// The returned values are percentages only. Tokens stay on this machine.
func CurrentUsage(ctx context.Context) (msg.Usage, error) {
	if err := EnsureCLIAuth(ctx); err != nil {
		return msg.Usage{}, err
	}
	token := readCLIAuth().AccessToken
	if token == "" {
		return msg.Usage{}, fmt.Errorf("no cli token")
	}
	usageRaw, err := dashboardCall(ctx, token, "GetCurrentPeriodUsage")
	if err != nil {
		if refreshErr := RefreshCLIAuth(ctx); refreshErr != nil {
			return msg.Usage{}, err
		}
		token = readCLIAuth().AccessToken
		usageRaw, err = dashboardCall(ctx, token, "GetCurrentPeriodUsage")
		if err != nil {
			return msg.Usage{}, err
		}
	}
	var usage struct {
		BillingCycleEnd flexInt `json:"billingCycleEnd"`
		PlanUsage       struct {
			AutoPercentUsed  float64 `json:"autoPercentUsed"`
			APIPercentUsed   float64 `json:"apiPercentUsed"`
			TotalPercentUsed float64 `json:"totalPercentUsed"`
		} `json:"planUsage"`
	}
	if json.Unmarshal(usageRaw, &usage) != nil {
		return msg.Usage{}, fmt.Errorf("usage response")
	}
	cycleEnd := int64(usage.BillingCycleEnd)
	out := msg.Usage{
		CursorModels: usage.PlanUsage.AutoPercentUsed,
		OtherModels:  usage.PlanUsage.APIPercentUsed,
		Total:        usage.PlanUsage.TotalPercentUsed,
		CycleEnd:     cycleEnd,
	}
	if planRaw, err := dashboardCall(ctx, token, "GetPlanInfo"); err == nil {
		var plan struct {
			PlanInfo struct {
				PlanName string `json:"planName"`
			} `json:"planInfo"`
		}
		if json.Unmarshal(planRaw, &plan) == nil {
			out.Plan = plan.PlanInfo.PlanName
		}
	}
	return out, nil
}

type flexInt int64

func (v *flexInt) UnmarshalJSON(raw []byte) error {
	text := strings.Trim(string(raw), `"`)
	if text == "" || text == "null" {
		*v = 0
		return nil
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return err
	}
	*v = flexInt(n)
	return nil
}

func dashboardCall(ctx context.Context, token, method string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, "https://api2.cursor.sh/aiserver.v1.DashboardService/"+method, bytes.NewReader([]byte("{}")))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("usage status %d", resp.StatusCode)
	}
	return body, nil
}
