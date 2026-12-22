package run

import (
	"encoding/json"
	"testing"
)

func TestUsageJSONKeepsPercentagesOnly(t *testing.T) {
	raw := []byte(`{"billingCycleEnd":"1700000000000","planUsage":{"autoPercentUsed":12.5,"apiPercentUsed":3,"totalPercentUsed":12.2},"displayMessage":"ignored"}`)
	var usage struct {
		BillingCycleEnd flexInt `json:"billingCycleEnd"`
		PlanUsage       struct {
			AutoPercentUsed  float64 `json:"autoPercentUsed"`
			APIPercentUsed   float64 `json:"apiPercentUsed"`
			TotalPercentUsed float64 `json:"totalPercentUsed"`
		} `json:"planUsage"`
	}
	if json.Unmarshal(raw, &usage) != nil {
		t.Fatal("decode")
	}
	if usage.PlanUsage.AutoPercentUsed != 12.5 || usage.PlanUsage.APIPercentUsed != 3 || usage.BillingCycleEnd != 1700000000000 {
		t.Fatalf("%+v cycle=%d", usage.PlanUsage, usage.BillingCycleEnd)
	}
}
