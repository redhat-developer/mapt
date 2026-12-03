package profile

import (
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func testStatusObject(name string, conditions ...map[string]interface{}) unstructured.Unstructured {
	list := make([]interface{}, 0, len(conditions))
	for _, c := range conditions {
		list = append(list, c)
	}
	return unstructured.Unstructured{Object: map[string]interface{}{
		"metadata": map[string]interface{}{"name": name},
		"status":   map[string]interface{}{"conditions": list},
	}}
}

func testCondition(condType, status string) map[string]interface{} {
	return map[string]interface{}{"type": condType, "status": status}
}

func TestPendingPools(t *testing.T) {
	tests := []struct {
		name  string
		pools []unstructured.Unstructured
		want  []string
	}{
		{
			name: "settled",
			pools: []unstructured.Unstructured{
				testStatusObject("master", testCondition("Updated", "True"), testCondition("Updating", "False")),
				testStatusObject("worker", testCondition("Updated", "True"), testCondition("Updating", "False")),
			},
			want: []string{},
		},
		{
			name: "rollout in flight",
			pools: []unstructured.Unstructured{
				testStatusObject("master", testCondition("Updated", "False"), testCondition("Updating", "True")),
				testStatusObject("worker", testCondition("Updated", "True"), testCondition("Updating", "False")),
			},
			want: []string{"master"},
		},
		{
			name: "new config not applied yet",
			pools: []unstructured.Unstructured{
				testStatusObject("master", testCondition("Updated", "True"), testCondition("Updating", "False")),
				testStatusObject("worker", testCondition("Updated", "False"), testCondition("Updating", "False")),
			},
			want: []string{"worker"},
		},
		{
			name:  "no condition",
			pools: []unstructured.Unstructured{testStatusObject("master")},
			want:  []string{"master"},
		},
		{
			name:  "no pool",
			pools: []unstructured.Unstructured{},
			want:  []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pendingPools(tt.pools)
			if len(got) != len(tt.want) {
				t.Fatalf("pendingPools() = %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("pendingPools() = %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func testNode(name, bootID, ready string) unstructured.Unstructured {
	n := testStatusObject(name, testCondition("Ready", ready))
	n.Object["status"].(map[string]interface{})["nodeInfo"] = map[string]interface{}{
		"bootID": bootID,
	}
	return n
}

func TestBootIDs(t *testing.T) {
	tests := []struct {
		name  string
		nodes []unstructured.Unstructured
		want  []string
		ok    bool
	}{
		{
			name:  "one ready node",
			nodes: []unstructured.Unstructured{testNode("crc", "7acf8254", "True")},
			want:  []string{"7acf8254"},
			ok:    true,
		},
		{
			name: "two ready nodes",
			nodes: []unstructured.Unstructured{
				testNode("crc", "7acf8254", "True"),
				testNode("crc-1", "e05a6f3c", "True"),
			},
			want: []string{"7acf8254", "e05a6f3c"},
			ok:   true,
		},
		{
			name:  "node not ready",
			nodes: []unstructured.Unstructured{testNode("crc", "7acf8254", "False")},
			ok:    false,
		},
		{
			name:  "no bootID",
			nodes: []unstructured.Unstructured{testNode("crc", "", "True")},
			ok:    false,
		},
		{
			name:  "no node",
			nodes: []unstructured.Unstructured{},
			ok:    false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := bootIDs(tt.nodes)
			if ok != tt.ok {
				t.Fatalf("bootIDs() ok = %v, want %v", ok, tt.ok)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("bootIDs() = %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("bootIDs() = %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestStableFor(t *testing.T) {
	now := time.Now()
	window := 2 * time.Minute
	tests := []struct {
		name string
		seen map[string]time.Time
		want bool
	}{
		{
			name: "held long enough",
			seen: map[string]time.Time{"7acf8254": now.Add(-3 * time.Minute)},
			want: true,
		},
		{
			name: "held for less than the window",
			seen: map[string]time.Time{"7acf8254": now.Add(-time.Minute)},
			want: false,
		},
		{
			name: "a node rebooted",
			seen: map[string]time.Time{
				"7acf8254": now.Add(-10 * time.Minute),
				"e05a6f3c": now.Add(-10 * time.Second),
			},
			want: false,
		},
		{
			name: "no node",
			seen: map[string]time.Time{},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stableFor(tt.seen, window, now); got != tt.want {
				t.Fatalf("stableFor() = %v, want %v", got, tt.want)
			}
		})
	}
}
