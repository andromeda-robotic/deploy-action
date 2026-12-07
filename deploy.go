// Copyright 2025 LiveKit, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/crane"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/server-sdk-go/v2/pkg/cloudagents"
)

func parseAttributes(input string) (map[string]string, error) {
	if input == "" {
		return nil, nil
	}
	var values map[string]interface{}
	if err := json.Unmarshal([]byte(input), &values); err != nil {
		return nil, fmt.Errorf("invalid ATTRIBUTES: %w", err)
	}
	if values == nil {
		return nil, fmt.Errorf("ATTRIBUTES must be a JSON object of strings")
	}
	attrs := make(map[string]string, len(values))
	for key, value := range values {
		text, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("ATTRIBUTES values must be strings")
		}
		attrs[key] = text
	}
	return attrs, nil
}

func deployArchive(ctx context.Context, client *cloudagents.Client, agentID, archive, deployment string, secrets []*livekit.AgentSecret, attrs map[string]string) (string, error) {
	if normalizeDeployment(deployment) != "" {
		return "", fmt.Errorf("IMAGE_TAR supports only production")
	}
	image, err := crane.Load(archive)
	if err != nil {
		return "", fmt.Errorf("load IMAGE_TAR: %w", err)
	}
	// Read the image before changing remote state; archive layers are loaded lazily.
	if _, err := image.Digest(); err != nil {
		return "", fmt.Errorf("read IMAGE_TAR: %w", err)
	}
	target, err := client.GetPushTarget(ctx, agentID)
	if err != nil {
		return "", fmt.Errorf("get push target: %w", err)
	}
	if target.ProxyHost == "" || target.Name == "" || target.Tag == "" {
		return "", fmt.Errorf("incomplete push target")
	}
	if len(secrets) > 0 {
		resp, err := client.UpdateAgentSecrets(ctx, &livekit.UpdateAgentSecretsRequest{AgentId: agentID, Secrets: secrets, Overwrite: false})
		if err != nil {
			return "", fmt.Errorf("update agent secrets: %w", err)
		}
		if !resp.Success {
			return "", fmt.Errorf("update agent secrets failed: %s", resp.Message)
		}
	}
	ref := fmt.Sprintf("%s/%s:%s", target.ProxyHost, target.Name, target.Tag)
	if err := crane.Push(image, ref, crane.WithContext(ctx), crane.WithTransport(client.NewRegistryTransport(attrs)), crane.WithAuth(authn.Anonymous)); err != nil {
		return "", fmt.Errorf("push IMAGE_TAR: %w", err)
	}
	return target.Tag, nil
}

func deployConfigured(ctx context.Context, client *cloudagents.Client, agentID, workingDir, deployment, archive string, secrets []*livekit.AgentSecret, attrs map[string]string) (string, error) {
	if archive != "" {
		return deployArchive(ctx, client, agentID, archive, deployment, secrets, attrs)
	}
	err := client.DeployAgentV2(ctx, agentID, os.DirFS(workingDir), secrets, attrs, deployment, []string{LiveKitTOMLFile}, os.Stderr)
	return "", err
}

func writeBuildVersion(version string) error {
	if strings.ContainsAny(version, "\r\n") {
		return fmt.Errorf("invalid build version")
	}
	path := os.Getenv("GITHUB_OUTPUT")
	if version == "" || path == "" {
		return nil
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(file, "build-version=%s\n", version)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	return closeErr
}
