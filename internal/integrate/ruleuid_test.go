package integrate

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

// Rule UIDs identify alert rules that are already deployed to Grafana, so they must
// never change. These values were produced by the original murmur3 implementation.
func TestGetRuleUIDIsStable(t *testing.T) {
	tests := []struct {
		conversionName string
		conversionID   string
		want           string
	}{
		{"", "00000000-0000-0000-0000-000000000000", "3f27c36b"},
		{"", "996f8884-9144-40e7-ac63-29090ccde9a0", "60c9b17"},
		{"", "ffffffff-ffff-ffff-ffff-ffffffffffff", "deb33947"},
		{"test_loki", "00000000-0000-0000-0000-000000000000", "a8322f48"},
		{"test_loki", "996f8884-9144-40e7-ac63-29090ccde9a0", "4c6260a8"},
		{"test_loki", "ffffffff-ffff-ffff-ffff-ffffffffffff", "6187777e"},
		{"conv_a-b.c", "00000000-0000-0000-0000-000000000000", "8a55441"},
		{"conv_a-b.c", "996f8884-9144-40e7-ac63-29090ccde9a0", "306f6f3c"},
		{"conv_a-b.c", "ffffffff-ffff-ffff-ffff-ffffffffffff", "a860aa7"},
		{"ünï", "00000000-0000-0000-0000-000000000000", "f270235"},
		{"ünï", "996f8884-9144-40e7-ac63-29090ccde9a0", "64be74df"},
		{"ünï", "ffffffff-ffff-ffff-ffff-ffffffffffff", "4a66148b"},
	}
	for _, tt := range tests {
		t.Run(tt.conversionName+"/"+tt.conversionID, func(t *testing.T) {
			assert.Equal(t, tt.want, getRuleUID(tt.conversionName, uuid.MustParse(tt.conversionID)))
		})
	}
}
