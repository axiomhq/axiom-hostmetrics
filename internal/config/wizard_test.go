package config

import (
	"testing"
)

const exampleCustomEndpoint = "https://my.example.com"

func TestEndpointIdxFor(t *testing.T) {
	tests := []struct {
		in   string
		want int
	}{
		{"", 0},
		{DefaultEndpoint, 0},
		{endpointEUCentral1, 1},
		{exampleCustomEndpoint, customEndpointIdx},
		{"http://nonsense", customEndpointIdx},
	}
	for _, tc := range tests {
		if got := endpointIdxFor(tc.in); got != tc.want {
			t.Errorf("endpointIdxFor(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestNewWizardModel_PresetEndpointSelected(t *testing.T) {
	initial := &Config{
		Version:  CurrentVersion,
		Endpoint: endpointEUCentral1,
	}
	m := NewWizard(initial)
	if m.endpointIdx != 1 {
		t.Errorf("endpointIdx = %d, want 1", m.endpointIdx)
	}
	if got := m.endpointValue(); got != initial.Endpoint {
		t.Errorf("endpointValue() = %q, want %q", got, initial.Endpoint)
	}
}

func TestNewWizardModel_CustomEndpointPrefilled(t *testing.T) {
	initial := &Config{
		Version:  CurrentVersion,
		Endpoint: "https://my.custom.example.com",
	}
	m := NewWizard(initial)
	if m.endpointIdx != customEndpointIdx {
		t.Errorf("endpointIdx = %d, want %d", m.endpointIdx, customEndpointIdx)
	}
	if got := m.endpointCustom.Value(); got != initial.Endpoint {
		t.Errorf("custom input value = %q, want %q", got, initial.Endpoint)
	}
	if got := m.endpointValue(); got != initial.Endpoint {
		t.Errorf("endpointValue() = %q, want %q", got, initial.Endpoint)
	}
}

func TestNewWizardModel_NilInitialUsesDefaults(t *testing.T) {
	m := NewWizard(nil)
	if m.endpointIdx != 0 {
		t.Errorf("endpointIdx = %d, want 0 (US East default)", m.endpointIdx)
	}
	if got := m.endpointValue(); got != DefaultEndpoint {
		t.Errorf("endpointValue() = %q, want %q", got, DefaultEndpoint)
	}
}

func TestWizardModel_BuildConfig_UsesSelectedEndpoint(t *testing.T) {
	m := NewWizard(&Config{
		Dataset:  "ds",
		Token:    "xaat-test1234",
		Endpoint: endpointEUCentral1,
	})
	cfg := m.buildConfig()
	if cfg.Endpoint != endpointEUCentral1 {
		t.Errorf("buildConfig Endpoint = %q", cfg.Endpoint)
	}
}

func TestWizardModel_BuildConfig_UsesCustomEndpoint(t *testing.T) {
	m := NewWizard(&Config{
		Dataset:  "ds",
		Token:    "xaat-test1234",
		Endpoint: exampleCustomEndpoint,
	})
	cfg := m.buildConfig()
	if cfg.Endpoint != exampleCustomEndpoint {
		t.Errorf("buildConfig Endpoint = %q", cfg.Endpoint)
	}
}

func TestWizardModel_SetEndpointIdx_TogglesCustomFocus(t *testing.T) {
	m := NewWizard(nil)
	m.setFocus(fieldEndpoint)

	m.setEndpointIdx(customEndpointIdx)
	if !m.endpointCustom.Focused() {
		t.Error("custom input should be focused when Custom selected")
	}

	m.setEndpointIdx(0)
	if m.endpointCustom.Focused() {
		t.Error("custom input should be blurred when non-custom selected")
	}
}
