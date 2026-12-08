package cmd

import (
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestRateLimitFlagDefault(t *testing.T) {
	flag := rootCmd.PersistentFlags().Lookup("rate-limit")
	if flag == nil {
		t.Fatal("expected --rate-limit flag on rootCmd, not found")
	}

	want := strconv.FormatFloat(defaultRateLimit, 'g', -1, 64)
	if flag.DefValue != want {
		t.Errorf("--rate-limit default = %q, want %q", flag.DefValue, want)
	}
}

func TestListConcurrencyFlagDefault(t *testing.T) {
	flag := listCmd.Flags().Lookup("concurrency")
	if flag == nil {
		t.Fatal("expected --concurrency flag on list, not found")
	}

	if flag.DefValue != strconv.Itoa(defaultListConcurrency) {
		t.Errorf("--concurrency default = %q, want %d", flag.DefValue, defaultListConcurrency)
	}
}

func TestResolveRateLimitRejectsNegative(t *testing.T) {
	t.Cleanup(func() {
		viper.Set("rate_limit", defaultRateLimit)
	})

	viper.Set("rate_limit", -1.0)

	_, err := resolveClientOptions()
	if err == nil || !strings.Contains(err.Error(), "--rate-limit must be 0 (no pacing) or greater") {
		t.Fatalf("resolveClientOptions() error = %v, want a negative rate-limit error", err)
	}
}

func TestResolveRateLimitAcceptsZeroAndFraction(t *testing.T) {
	tests := []struct {
		name  string
		value float64
	}{
		{"zero disables pacing", 0},
		{"fractional rate", 0.5},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Cleanup(func() {
				viper.Set("rate_limit", defaultRateLimit)
			})

			viper.Set("rate_limit", tt.value)

			opts, err := resolveClientOptions()
			if err != nil {
				t.Fatalf("resolveClientOptions() error = %v", err)
			}

			if opts.RateLimit != tt.value {
				t.Errorf("RateLimit = %v, want %v", opts.RateLimit, tt.value)
			}
		})
	}
}
