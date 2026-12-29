// SPDX-License-Identifier: GPL-3.0-or-later

package surface

import (
	"encoding/json"
	"strings"

	"github.com/nbsean/HomeNet/internal/intent"
	"github.com/nbsean/HomeNet/internal/nezha"
	"github.com/nbsean/HomeNet/internal/vault"
)

// Preserve the wire order and derive protocol support from the validators.
func contractCapsFields() string {
	return capsPrefix + strings.Join(vault.CAPinProtocols(), `","`) +
		capsMiddle + strings.Join(nezha.DeployProtocols(), `","`) + capsSuffix
}

// statusCapabilities is status.capabilities.
func statusCapabilities() json.RawMessage {
	return json.RawMessage("{" + contractCapsFields() + "}")
}

// intentCapabilities is intent_get.capabilities: the static intent payload
// plus the same feature keys as status.
func intentCapabilities() json.RawMessage {
	c := string(intent.Capabilities())
	return json.RawMessage(strings.TrimSuffix(c, "}") + "," + contractCapsFields() + "}")
}

// addContract adds the contract keys to a status / intent_get reply.
func addContract(out map[string]any, caps json.RawMessage) {
	out["contract"] = contractVersion
	out["contract_max"] = contractMax
	out["capabilities"] = caps
}
