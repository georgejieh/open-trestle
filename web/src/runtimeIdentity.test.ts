import { describe, expect, it } from "vitest";
import {
  runtimeConfigurationIdentity,
  runtimeStatusIdentity,
  type RuntimeConfigurationWire,
} from "./runtimeIdentity";

const handlers = [
  { kind: "acquire_source", identity: "a".repeat(64) },
  { kind: "build_change", identity: "b".repeat(64) },
  { kind: "inspect_deterministic", identity: "c".repeat(64) },
];

describe("Runtime Go identity parity", () => {
  it("matches the production parser Go golden", async () => {
    const configuration: RuntimeConfigurationWire = {
      tenant_id: "tenant-a",
      repository_ids: ["repo-a"],
      metadata_backend: "local",
      artifact_backend: "local",
      artifact_protection: "process_private",
      notification_backend: "process_local",
      rate_limit_backend: "process_local",
      review_mode: "disabled",
      webhook_ingress: false,
      local_workers: false,
      publication_enabled: false,
      publication_fence_verified: false,
      route_count: 0,
      handlers: null,
    };
    const configuration_identity =
      await runtimeConfigurationIdentity(configuration);
    expect(configuration_identity).toBe(
      "ce90bb8d2e73c3aaff84862a095f0731cbbca85921afb517991650a553284b02",
    );
    expect(
      await runtimeStatusIdentity({
        configuration_identity,
        tenant_id: "tenant-a",
        repository_id: "repo-a",
        observed_at: "2026-09-03T12:00:00Z",
        ready: true,
        configuration,
        components: [],
      }),
    ).toBe("bc22b9e265bf7e1ec2f93925fe051f837038af59e262d050ad78c9a1aebceb82");
  });

  it("matches the packaged local single-node Go golden", async () => {
    const configuration: RuntimeConfigurationWire = {
      tenant_id: "tenant-a",
      repository_ids: ["repository-a"],
      metadata_backend: "local",
      artifact_backend: "local",
      artifact_protection: "process_private",
      notification_backend: "process_local",
      rate_limit_backend: "process_local",
      review_mode: "local",
      webhook_ingress: false,
      local_workers: true,
      publication_enabled: false,
      publication_fence_verified: false,
      route_count: 0,
      handlers,
    };
    const configuration_identity =
      await runtimeConfigurationIdentity(configuration);
    expect(configuration_identity).toBe(
      "f5c582f1c537a565a18c40d8885be825c7208f5612d3a2c6b86a0d265968cbd3",
    );
    expect(
      await runtimeStatusIdentity({
        configuration_identity,
        tenant_id: "tenant-a",
        repository_id: "repository-a",
        observed_at: "2026-10-03T05:00:00Z",
        ready: true,
        configuration,
        components: [
          { name: "local_workers", state: "ready" },
          { name: "task_notifications", state: "ready" },
        ],
      }),
    ).toBe("cc01ce3a04bc8814b35ec96c2188d0351bc4624591644c88f8103774d3cbf33e");
  });

  it("matches the empty disabled Go golden with null handlers", async () => {
    const configuration: RuntimeConfigurationWire = {
      tenant_id: "tenant-a",
      repository_ids: ["repository-a"],
      metadata_backend: "local",
      artifact_backend: "local",
      artifact_protection: "process_private",
      notification_backend: "process_local",
      rate_limit_backend: "process_local",
      review_mode: "disabled",
      webhook_ingress: false,
      local_workers: false,
      publication_enabled: false,
      publication_fence_verified: false,
      route_count: 0,
      handlers: null,
    };
    const configuration_identity =
      await runtimeConfigurationIdentity(configuration);
    expect(configuration_identity).toBe(
      "033b8c144f637795f4ce7055f7890674d0e1040d2cca890680d207393db61a2c",
    );
    expect(
      await runtimeStatusIdentity({
        configuration_identity,
        tenant_id: "tenant-a",
        repository_id: "repository-a",
        observed_at: "2026-10-03T05:00:00Z",
        ready: true,
        configuration,
        components: [],
      }),
    ).toBe("0e91daa15fa1168a28672b5513676c909e45bdad24b763eef29b025525df3b7d");
  });
});
