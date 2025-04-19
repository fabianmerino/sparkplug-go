package protobuf

import (
	"testing"

	"github.com/fabianmerino/sparkplug-host-app/internal/core/domain"
	"github.com/fabianmerino/sparkplug-host-app/internal/core/ports"
	"google.golang.org/protobuf/proto"
)

func TestCreateAndExtractRoundtrip(t *testing.T) {
	// Prepare sample metrics
	metrics := []ports.MetricPayload{
		{Name: "m1", DataType: string(domain.MetricDataTypeInt32), Value: 42},
		{Name: "m2", DataType: string(domain.MetricDataTypeString), Value: "foo"},
	}
	// Create payload
	p, err := CreateSparkplugPayload(metrics)
	if err != nil {
		t.Fatalf("CreateSparkplugPayload failed: %v", err)
	}
	// Marshall to bytes
	data, err := proto.Marshal(p)
	if err != nil {
		t.Fatalf("proto.Marshal failed: %v", err)
	}
	// Unmarshal into new struct
	var p2 Payload
	if err := proto.Unmarshal(data, &p2); err != nil {
		t.Fatalf("proto.Unmarshal failed: %v", err)
	}
	// Check sequence number and UUID
	if p2.GetSeq() != p.GetSeq() {
		t.Errorf("Seq mismatch: got %d want %d", p2.GetSeq(), p.GetSeq())
	}
	if p2.GetUuid() != p.GetUuid() {
		t.Errorf("Uuid mismatch: got %s want %s", p2.GetUuid(), p.GetUuid())
	}
	// Extract domain metrics
	domainMetrics, err := ExtractDomainMetrics(&p2, "GID", "NID", "DID")
	if err != nil {
		t.Fatalf("ExtractDomainMetrics failed: %v", err)
	}
	if len(domainMetrics) != len(metrics) {
		t.Fatalf("Expected %d metrics, got %d", len(metrics), len(domainMetrics))
	}
	// Validate values
	for i, dm := range domainMetrics {
		if dm.Name != metrics[i].Name {
			t.Errorf("Metric %d name: got %s want %s", i, dm.Name, metrics[i].Name)
		}
		switch v := dm.Value.(type) {
		case int:
			if v != metrics[i].Value.(int) {
				t.Errorf("Metric %d value: got %v want %v", i, v, metrics[i].Value)
			}
		case string:
			if v != metrics[i].Value.(string) {
				t.Errorf("Metric %d value: got %v want %v", i, v, metrics[i].Value)
			}
		default:
			t.Errorf("Metric %d value has unexpected type %T", i, v)
		}
	}
}

func TestSequenceIncrements(t *testing.T) {
	_, err := CreateSparkplugPayload(nil)
	if err != nil {
		t.Fatalf("First call failed: %v", err)
	}
	p2, err := CreateSparkplugPayload(nil)
	if err != nil {
		t.Fatalf("Second call failed: %v", err)
	}
	if p2.GetSeq() <= 1 {
		t.Errorf("Expected seq>1 on second call, got %d", p2.GetSeq())
	}
}
