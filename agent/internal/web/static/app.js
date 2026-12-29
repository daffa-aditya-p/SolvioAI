(function () {
  "use strict";

  const POLL_MS = 5000;
  let allTools = [];
  let activeFilter = "all";
  let timerId = null;

  const byId = (id) => document.getElementById(id);

  function setText(id, value) {
    const el = byId(id);
    if (el) el.textContent = value;
  }

  function formatDuration(seconds) {
    const s = Math.max(0, Number(seconds) || 0);
    if (s < 60) return `${s}s`;
    const m = Math.floor(s / 60);
    const remS = s % 60;
    if (m < 60) return `${m}m ${remS}s`;
    const h = Math.floor(m / 60);
    const remM = m % 60;
    return `${h}h ${remM}m`;
  }

  function setFlag(id, ok, yesLabel, noLabel) {
    const el = byId(id);
    if (!el) return;
    el.textContent = ok ? yesLabel : noLabel;
    el.style.color = ok ? "var(--color-approve)" : "var(--color-accent)";
  }

  function renderTools() {
    const tbody = byId("tools-tbody");
    if (!tbody) return;
    tbody.replaceChildren();

    const filtered = activeFilter === "all"
      ? allTools
      : allTools.filter((t) => t.category === activeFilter);

    if (filtered.length === 0) {
      const tr = document.createElement("tr");
      const td = document.createElement("td");
      td.colSpan = 4;
      td.className = "muted";
      td.textContent = "No tools match the selected filter.";
      tr.appendChild(td);
      tbody.appendChild(tr);
      return;
    }

    for (const tool of filtered) {
      const tr = document.createElement("tr");

      const tdName = document.createElement("td");
      const nameCode = document.createElement("code");
      nameCode.textContent = tool.name;
      tdName.appendChild(nameCode);

      const tdCat = document.createElement("td");
      const pill = document.createElement("span");
      pill.className = `pill pill-${tool.category}`;
      pill.textContent = tool.category;
      tdCat.appendChild(pill);

      const tdEndpoint = document.createElement("td");
      const epCode = document.createElement("code");
      epCode.textContent = tool.endpoint;
      tdEndpoint.appendChild(epCode);

      const tdDesc = document.createElement("td");
      tdDesc.textContent = tool.description;

      tr.append(tdName, tdCat, tdEndpoint, tdDesc);
      tbody.appendChild(tr);
    }
  }

  function renderDeployments(targets) {
    const tbody = byId("deploy-tbody");
    if (!tbody) return;
    tbody.replaceChildren();

    for (const row of targets || []) {
      const tr = document.createElement("tr");

      const tdTarget = document.createElement("td");
      const strong = document.createElement("strong");
      strong.textContent = row.target;
      tdTarget.appendChild(strong);

      const tdEntry = document.createElement("td");
      const code = document.createElement("code");
      code.textContent = row.entrypoint;
      tdEntry.appendChild(code);

      const tdAsync = document.createElement("td");
      const badge = document.createElement("span");
      badge.className = row.async202Supported ? "pill pill-callback" : "pill pill-action";
      badge.textContent = row.async202Supported ? "Supported" : "Sync Only";
      tdAsync.appendChild(badge);

      const tdNote = document.createElement("td");
      tdNote.textContent = row.note;

      tr.append(tdTarget, tdEntry, tdAsync, tdNote);
      tbody.appendChild(tr);
    }
  }

  function updateUI(meta, readyOk) {
    const readyEl = byId("readiness-state");
    if (readyEl) {
      readyEl.classList.remove("status-ready", "status-not-ready", "status-pending");
      if (readyOk && meta.ready) {
        readyEl.textContent = "Ready";
        readyEl.classList.add("status-ready");
      } else {
        readyEl.textContent = "Not ready";
        readyEl.classList.add("status-not-ready");
      }
    }

    setText("execution-mode", String(meta.executionMode || "async").toUpperCase());
    setText("model-id", meta.model && meta.model.configured ? meta.model.modelId : "Unconfigured");
    setText("last-sync", new Date().toLocaleTimeString([], { hour12: false }));

    const banner = byId("missing-banner");
    const missing = Array.isArray(meta.missing) ? meta.missing : [];
    if (banner) {
      if (!readyOk || !meta.ready || missing.length > 0) {
        banner.hidden = false;
        setText("missing-title", missing.length > 0 ? "Configuration incomplete" : "Service not ready");
        setText(
          "missing-detail",
          missing.length > 0
            ? `Missing or placeholder environment variables: ${missing.join(", ")}.`
            : "The ADK runner is not initialized yet."
        );
      } else {
        banner.hidden = true;
      }
    }

    const m = meta.metrics || {};
    setText("uptime-readout", `Uptime: ${formatDuration(m.uptimeSeconds)}`);
    setText("metric-active", String(m.activeRuns ?? 0));
    setText("metric-completed", String(m.completedTotal ?? 0));
    setText("metric-needs-input", String(m.needsInputTotal ?? 0));
    setText("metric-manual-review", String(m.needsManualReviewTotal ?? 0));
    setText("metric-failed", String(m.failedTotal ?? 0));
    setText("metric-replans", String(m.replanningTotal ?? 0));
    setText("metric-tool-calls", String(m.toolCallsTotal ?? 0));
    setText("metric-duplicates", String(m.duplicateSkippedTotal ?? 0));

    const l = meta.limits || {};
    setText("limit-iterations", `${l.maxIterations ?? "—"} turns`);
    setText("limit-tool-calls", `${l.maxToolCalls ?? "—"} calls`);
    setText("limit-concurrency", `${l.maxConcurrency ?? "—"} parallel`);
    setText("limit-timeout", `${l.runTimeoutSeconds ?? "—"}s`);
    setText("limit-watchdog", `${l.coreWatchdogSeconds ?? 240}s (Core)`);
    setText("limit-heartbeat", `Every ${l.heartbeatIntervalSeconds ?? 60}s`);
    setText("limit-core-timeout", `${l.coreApiTimeoutSeconds ?? "—"}s`);
    setText("limit-shutdown", `${l.shutdownTimeoutSeconds ?? "—"}s`);

    setText("wire-adk", meta.adkVersion || "google.golang.org/adk v1.11.0");
    setText("wire-env", meta.appEnv || "—");
    setFlag("wire-gemini-key", Boolean(meta.model && meta.model.apiKeyPresent), "Configured", "Missing");
    setText("wire-temp", meta.model ? String(meta.model.temperature) : "—");
    setText("wire-custom-url", meta.model && meta.model.customEndpoint ? "Override active" : "Default Google API");
    setFlag("wire-core-url", Boolean(meta.coreBackend && meta.coreBackend.configured), "Configured", "Missing");
    setFlag("wire-a2c-key", Boolean(meta.coreBackend && meta.coreBackend.agentToCoreKeyPresent), "Configured", "Missing");
    setFlag("wire-c2a-key", Boolean(meta.coreBackend && meta.coreBackend.coreToAgentKeyPresent), "Configured", "Missing");

    allTools = Array.isArray(meta.tools) ? meta.tools : [];
    renderTools();
    renderDeployments(meta.deploymentTargets);
  }

  async function refresh() {
    const btn = byId("refresh-btn");
    if (btn) btn.disabled = true;
    try {
      const [metaRes, readyRes] = await Promise.all([
        fetch("/api/meta", { cache: "no-store" }),
        fetch("/health/ready", { cache: "no-store" }),
      ]);
      if (!metaRes.ok) {
        throw new Error(`HTTP ${metaRes.status}`);
      }
      const meta = await metaRes.json();
      updateUI(meta, readyRes.ok);
    } catch (_err) {
      const readyEl = byId("readiness-state");
      if (readyEl) {
        readyEl.classList.remove("status-ready", "status-pending");
        readyEl.classList.add("status-not-ready");
        readyEl.textContent = "Unreachable";
      }
      const banner = byId("missing-banner");
      if (banner) {
        banner.hidden = false;
        setText("missing-title", "Telemetry refresh failed");
        setText("missing-detail", "Unable to reach /api/meta or /health/ready on this server.");
      }
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  function startPolling() {
    if (timerId !== null) return;
    timerId = window.setInterval(() => {
      if (!document.hidden) refresh();
    }, POLL_MS);
  }

  function stopPolling() {
    if (timerId !== null) {
      window.clearInterval(timerId);
      timerId = null;
    }
  }

  function initFilters() {
    const buttons = document.querySelectorAll(".filter-btn");
    for (const btn of buttons) {
      btn.addEventListener("click", () => {
        for (const other of buttons) other.classList.remove("active");
        btn.classList.add("active");
        activeFilter = btn.getAttribute("data-filter") || "all";
        renderTools();
      });
    }
  }

  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) {
      refresh();
      startPolling();
    } else {
      stopPolling();
    }
  });

  const refreshBtn = byId("refresh-btn");
  if (refreshBtn) refreshBtn.addEventListener("click", refresh);

  initFilters();
  refresh();
  startPolling();
})();
