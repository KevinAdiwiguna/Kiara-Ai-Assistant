(() => {
  "use strict";

  const elements = {
    connectionStatus: document.getElementById("connection-status"),
    connectionLabel: document.getElementById("connection-label"),
    refreshButton: document.getElementById("refresh-button"),
    tallyTotal: document.getElementById("tally-total"),
    tallyFilled: document.getElementById("tally-filled"),
    tallySensitive: document.getElementById("tally-sensitive"),
    searchInput: document.getElementById("search-input"),
    groupNav: document.getElementById("group-nav"),
    stateLoading: document.getElementById("state-loading"),
    stateError: document.getElementById("state-error"),
    errorMessage: document.getElementById("error-message"),
    retryButton: document.getElementById("retry-button"),
    content: document.getElementById("content"),
    searchSummary: document.getElementById("search-summary"),
    sections: document.getElementById("sections"),
    stateEmpty: document.getElementById("state-empty"),
    saveDock: document.getElementById("save-dock"),
    pendingCount: document.getElementById("pending-count"),
    discardButton: document.getElementById("discard-button"),
    saveButton: document.getElementById("save-button"),
    toast: document.getElementById("toast"),
    observability: document.getElementById("observability"),
    observabilityBody: document.getElementById("observability-body"),
    observabilityMeta: document.getElementById("observability-meta"),
  };

  let snapshot = null;
  let entriesByKey = new Map();
  let groupsById = new Map();
  let sectionRefs = new Map();
  let fieldRefs = new Map();
  const drafts = new Map();
  const lastErrors = new Map();
  let activeGroup = "all";
  let query = "";
  let saving = false;
  let loading = false;
  let toastTimer = 0;
  let fieldSequence = 0;

  function createEl(tag, className, text) {
    const node = document.createElement(tag);
    if (className !== undefined && className !== "") {
      node.className = className;
    }
    if (text !== undefined) {
      node.textContent = text;
    }
    return node;
  }

  function isRecord(value) {
    return typeof value === "object" && value !== null && !Array.isArray(value);
  }

  function describeError(error) {
    if (error instanceof Error && error.message !== "") {
      return error.message;
    }
    return String(error);
  }

  function setConnection(state) {
    const labels = {
      ok: "Terhubung ke agentd",
      loading: "Menyambung ke agentd…",
      error: "Tidak terhubung ke agentd",
    };
    elements.connectionStatus.dataset.state = state;
    elements.connectionLabel.textContent = labels[state] ?? labels.loading;
  }

  function showToast(message, kind = "info") {
    window.clearTimeout(toastTimer);
    elements.toast.textContent = message;
    elements.toast.dataset.kind = kind;
    elements.toast.classList.add("is-visible");
    toastTimer = window.setTimeout(() => {
      elements.toast.classList.remove("is-visible");
    }, kind === "error" ? 6200 : 4200);
  }

  async function readErrorDetail(response) {
    try {
      const body = await response.json();
      if (isRecord(body)) {
        if (typeof body.error === "string" && body.error.trim() !== "") {
          return body.error.trim();
        }
        if (typeof body.message === "string" && body.message.trim() !== "") {
          return body.message.trim();
        }
      }
    } catch {
      // Abaikan body yang bukan JSON.
    }
    return `Permintaan gagal (HTTP ${response.status})`;
  }

  function validateSnapshot(payload) {
    if (
      !isRecord(payload) ||
      !Array.isArray(payload.groups) ||
      !Array.isArray(payload.fields) ||
      !Array.isArray(payload.entries)
    ) {
      throw new Error("Respons konfigurasi dari daemon tidak valid");
    }
    return payload;
  }

  async function requestSnapshot() {
    const response = await fetch("/api/config", {
      headers: { accept: "application/json" },
      cache: "no-store",
    });
    if (!response.ok) {
      throw new Error(await readErrorDetail(response));
    }
    let payload;
    try {
      payload = await response.json();
    } catch {
      throw new Error("Respons konfigurasi dari daemon bukan JSON yang valid");
    }
    return validateSnapshot(payload);
  }

  function formatTimestamp(raw) {
    if (typeof raw !== "string" || raw.trim() === "") {
      return "";
    }
    const date = new Date(raw);
    if (Number.isNaN(date.getTime())) {
      return raw;
    }
    try {
      return new Intl.DateTimeFormat("id-ID", {
        day: "numeric",
        month: "short",
        year: "numeric",
        hour: "2-digit",
        minute: "2-digit",
      }).format(date);
    } catch {
      return date.toLocaleString();
    }
  }

  function formatClock(raw) {
    if (typeof raw !== "string" || raw.trim() === "") {
      return "–";
    }
    const date = new Date(raw);
    if (Number.isNaN(date.getTime())) {
      return raw;
    }
    try {
      return new Intl.DateTimeFormat("id-ID", {
        hour: "2-digit",
        minute: "2-digit",
        second: "2-digit",
      }).format(date);
    } catch {
      return date.toLocaleTimeString();
    }
  }

  function formatMs(value) {
    if (typeof value !== "number" || !Number.isFinite(value)) {
      return "–";
    }
    if (value >= 1000) {
      return `${(value / 1000).toFixed(2)} dtk`;
    }
    return `${Math.round(value)} ms`;
  }

  function requestObservability() {
    return fetch("/api/observability", {
      headers: { accept: "application/json" },
      cache: "no-store",
    }).then(async (response) => {
      if (!response.ok) {
        throw new Error(await readErrorDetail(response));
      }
      return response.json();
    });
  }

  function buildObservabilityCard(label, stat, hint) {
    const card = createEl("div", "obs-card");
    const top = createEl("div", "obs-card-top");
    top.append(createEl("span", "obs-card-label", label));
    if (stat !== null && typeof stat === "object" && typeof stat.count === "number") {
      top.append(createEl("span", "obs-card-count", `${stat.count} sampel`));
    }
    card.append(top);
    const value = stat !== null && typeof stat === "object" ? stat.avgMs : null;
    card.append(createEl("strong", "obs-card-value", formatMs(value)));
    const meta = stat !== null && typeof stat === "object"
      ? `p50 ${formatMs(stat.p50Ms)} · p95 ${formatMs(stat.p95Ms)}`
      : "Belum ada sampel";
    card.append(createEl("span", "obs-card-meta", meta));
    if (hint !== "") {
      card.append(createEl("span", "obs-card-hint", hint));
    }
    return card;
  }

  function buildObservabilityTable(recent) {
    const wrap = createEl("div", "obs-table-wrap");
    const table = createEl("table", "obs-table");
    const thead = document.createElement("thead");
    const headRow = document.createElement("tr");
    for (const label of ["Waktu", "VAD", "STT", "LLM TTFT", "Tool", "TTS", "Total E2E"]) {
      headRow.append(createEl("th", "", label));
    }
    thead.append(headRow);
    const tbody = document.createElement("tbody");
    const rows = Array.isArray(recent) ? recent.slice(0, 12) : [];
    for (const raw of rows) {
      if (!isRecord(raw)) {
        continue;
      }
      const row = document.createElement("tr");
      row.append(
        createEl("td", "obs-time", formatClock(raw.capturedAt)),
        createEl("td", "", formatMs(raw.vadEndMs)),
        createEl("td", "", formatMs(raw.sttFinalMs)),
        createEl("td", "", formatMs(raw.llmFirstContentMs)),
        createEl("td", "", formatMs(raw.toolTotalMs)),
        createEl("td", "", formatMs(raw.ttsFirstAudioMs)),
        createEl("td", "obs-total", formatMs(raw.totalE2eMs)),
      );
      tbody.append(row);
    }
    table.append(thead, tbody);
    wrap.append(table);
    return wrap;
  }

  function renderObservability(payload) {
    if (!isRecord(payload) || payload.ok !== true) {
      elements.observability.hidden = true;
      return;
    }
    const metrics = isRecord(payload.metrics) ? payload.metrics : {};
    const total = typeof payload.totalSamples === "number" ? payload.totalSamples : 0;
    elements.observability.hidden = false;
    elements.observabilityMeta.textContent = total > 0
      ? `${total} sampel · ${formatClock(payload.generatedAt)}`
      : "belum ada sampel";

    const grid = createEl("div", "obs-grid");
    grid.append(
      buildObservabilityCard("Total E2E", metrics.totalE2e ?? null, "VAD selesai → audio pertama diputar"),
      buildObservabilityCard("LLM TTFT", metrics.llmFirstContent ?? null, "Request LLM → delta konten pertama"),
      buildObservabilityCard("STT final", metrics.sttFinal ?? null, "Segmen dipotong → transkrip final"),
      buildObservabilityCard("TTS first audio", metrics.ttsFirstAudio ?? null, "Request TTS → audio pertama siap"),
    );

    const body = createEl("div", "obs-details");
    if (Array.isArray(payload.recent) && payload.recent.length > 0) {
      body.append(buildObservabilityTable(payload.recent));
    } else {
      body.append(createEl("p", "obs-empty", "Belum ada sampel latency. Ucapkan sesuatu ke Kiara di voice channel untuk mulai mengumpulkan metrik."));
    }
    elements.observabilityBody.replaceChildren(grid, body);
  }

  async function refreshObservability() {
    try {
      const payload = await requestObservability();
      renderObservability(payload);
    } catch {
      if (elements.observability !== null) {
        elements.observability.hidden = true;
      }
    }
  }

  function updateTally() {
    if (snapshot === null) {
      return;
    }
    const entries = snapshot.entries;
    elements.tallyTotal.textContent = String(entries.length);
    elements.tallyFilled.textContent = String(entries.filter((entry) => entry.value.trim() !== "").length);
    elements.tallySensitive.textContent = String(entries.filter((entry) => entry.sensitive === true).length);
  }

  function updateDock() {
    const count = drafts.size;
    elements.saveDock.hidden = count === 0;
    elements.pendingCount.textContent = `${count} perubahan`;
    elements.saveButton.disabled = saving || count === 0;
    elements.discardButton.disabled = saving || count === 0;
    elements.saveButton.textContent = saving ? "Menyimpan…" : "Simpan perubahan";
    document.body.classList.toggle("is-saving", saving);
  }

  function updateFieldPresentation(key) {
    const ref = fieldRefs.get(key);
    if (ref === undefined) {
      return;
    }
    const dirty = drafts.has(key);
    ref.fieldEl.classList.toggle("is-dirty", dirty);

    let status = "";
    const error = lastErrors.get(key);
    if (error !== undefined) {
      status = `Gagal disimpan: ${error}`;
    } else if (dirty) {
      if (ref.sensitive && drafts.get(key) === "") {
        status = "Nilai tersimpan akan dikosongkan saat disimpan.";
      } else {
        status = "Perubahan belum disimpan.";
      }
    }
    ref.statusEl.textContent = status;
    ref.statusEl.classList.toggle("is-error", error !== undefined);

    if (ref.clearButton !== null) {
      const markedClear = ref.sensitive && drafts.get(key) === "";
      ref.clearButton.textContent = markedClear ? "Batal kosongkan" : "Kosongkan nilai";
      ref.clearButton.setAttribute(
        "aria-label",
        markedClear ? `Batalkan pengosongan ${ref.label}` : `Kosongkan nilai ${ref.label}`,
      );
    }
  }

  function updateAllFieldPresentations() {
    for (const key of fieldRefs.keys()) {
      updateFieldPresentation(key);
    }
  }

  function onNonSensitiveInput(key, value, originalValue) {
    if (value === originalValue) {
      drafts.delete(key);
    } else {
      drafts.set(key, value);
    }
    lastErrors.delete(key);
    updateFieldPresentation(key);
    updateDock();
  }

  function onSensitiveInput(key, value) {
    if (value === "") {
      if (drafts.get(key) !== "") {
        drafts.delete(key);
      }
    } else {
      drafts.set(key, value);
    }
    lastErrors.delete(key);
    updateFieldPresentation(key);
    updateDock();
  }

  function toggleClearSensitive(key, input) {
    if (drafts.get(key) === "") {
      drafts.delete(key);
    } else {
      drafts.set(key, "");
    }
    input.value = "";
    input.type = "password";
    lastErrors.delete(key);
    const ref = fieldRefs.get(key);
    if (ref !== undefined && ref.toggleButton !== null) {
      ref.toggleButton.textContent = "Tampilkan";
      ref.toggleButton.setAttribute("aria-pressed", "false");
    }
    updateFieldPresentation(key);
    updateDock();
  }

  function buildRangeHint(field) {
    if (typeof field.min !== "number" || typeof field.max !== "number") {
      return null;
    }
    const hint = createEl("div", "range-hint");
    const left = `Min ${field.min}`;
    hint.append(
      createEl("span", "", typeof field.step === "number" ? `${left} · langkah ${field.step}` : left),
      createEl("span", "", `Maks ${field.max}`),
    );
    return hint;
  }

  function buildStoredSecret(entry) {
    const stored = createEl("div", "stored-secret");
    if (entry.value !== "") {
      stored.append(document.createTextNode("Tersimpan:"), createEl("code", "", entry.value));
    } else {
      stored.textContent = "Belum ada nilai tersimpan.";
    }
    return stored;
  }

  function buildField(field, group) {
    fieldSequence += 1;
    const suffix = field.key.replace(/[^a-zA-Z0-9_-]/g, "_");
    const controlId = `cfg-${fieldSequence}-${suffix}`;
    const descId = `desc-${fieldSequence}-${suffix}`;
    const statusId = `status-${fieldSequence}-${suffix}`;

    const entry = entriesByKey.get(field.key) ?? {
      key: field.key,
      value: "",
      sensitive: field.sensitive === true,
    };
    const sensitive = field.sensitive === true || entry.sensitive === true || field.kind === "password";
    const options = Array.isArray(field.options) ? field.options.filter((item) => typeof item === "string") : [];

    const fieldEl = createEl("div", "field");
    fieldEl.dataset.key = field.key;
    fieldEl.dataset.group = field.group;

    const info = createEl("div", "field-info");
    const head = createEl("div", "field-head");
    const label = createEl("label", "", field.label);
    label.htmlFor = controlId;
    head.append(label);
    if (typeof field.provider === "string" && field.provider.trim() !== "") {
      const providerBadge = createEl("span", "badge badge-provider", field.provider.trim());
      providerBadge.dataset.provider = field.provider.trim().toLowerCase();
      head.append(providerBadge);
    }
    if (sensitive) {
      head.append(createEl("span", "badge badge-sensitive", "Sensitif"));
    }
    if (field.legacy === true) {
      head.append(createEl("span", "badge badge-legacy", "Format lama"));
    }

    const desc = createEl("p", "field-desc", field.description);
    desc.id = descId;
    info.append(head, desc);

    const meta = createEl("div", "field-meta");
    meta.append(createEl("code", "field-key", field.key));
    const updatedLabel = formatTimestamp(entry.updatedAt);
    if (updatedLabel !== "") {
      meta.append(createEl("span", "field-updated", `Diperbarui ${updatedLabel}`));
    }
    info.append(meta);

    const controlWrap = createEl("div", "field-control");
    let control;
    let toggleButton = null;
    let clearButton = null;

    if (sensitive) {
      const input = createEl("input", "control");
      input.type = "password";
      input.id = controlId;
      input.autocomplete = "off";
      input.spellcheck = false;
      input.setAttribute("autocapitalize", "off");
      const emptyPlaceholder = typeof field.placeholder === "string" && field.placeholder.trim() !== ""
        ? field.placeholder.trim()
        : "Belum diisi — masukkan nilai";
      input.placeholder = entry.value !== ""
        ? "Masukkan nilai baru untuk mengganti"
        : emptyPlaceholder;
      input.value = drafts.has(field.key) ? drafts.get(field.key) : "";
      input.addEventListener("input", () => {
        onSensitiveInput(field.key, input.value);
      });
      control = input;

      const actions = createEl("div", "control-actions");
      toggleButton = createEl("button", "mini-button", "Tampilkan");
      toggleButton.type = "button";
      toggleButton.setAttribute("aria-pressed", "false");
      toggleButton.setAttribute("aria-label", `Tampilkan atau sembunyikan ${field.label}`);
      toggleButton.addEventListener("click", () => {
        const reveal = input.type === "password";
        input.type = reveal ? "text" : "password";
        toggleButton.textContent = reveal ? "Sembunyikan" : "Tampilkan";
        toggleButton.setAttribute("aria-pressed", reveal ? "true" : "false");
      });
      actions.append(toggleButton);

      if (entry.value !== "") {
        clearButton = createEl("button", "mini-button", "Kosongkan nilai");
        clearButton.type = "button";
        clearButton.addEventListener("click", () => {
          toggleClearSensitive(field.key, input);
        });
        actions.append(clearButton);
      }

      controlWrap.append(buildStoredSecret(entry), actions);
      controlWrap.append(control);
    } else if (field.kind === "combobox") {
      const input = createEl("input", "control");
      input.type = "text";
      input.id = controlId;
      input.autocomplete = "off";
      input.spellcheck = false;
      input.setAttribute("autocapitalize", "off");
      if (typeof field.placeholder === "string") {
        input.placeholder = field.placeholder;
      }
      const listId = `${controlId}-options`;
      if (options.length > 0) {
        const datalist = createEl("datalist");
        datalist.id = listId;
        for (const value of options) {
          const option = document.createElement("option");
          option.value = value;
          datalist.append(option);
        }
        input.setAttribute("list", listId);
        controlWrap.append(datalist);
      }
      const original = entry.value;
      input.value = drafts.has(field.key) ? drafts.get(field.key) : original;
      input.addEventListener("input", () => {
        onNonSensitiveInput(field.key, input.value, original);
      });
      control = input;
      controlWrap.append(input);
    } else if (field.kind === "select") {
      const select = createEl("select", "control");
      select.id = controlId;
      const original = entry.value;
      const selectable = [...options];
      if (!selectable.includes(original) && original !== "") {
        selectable.push(original);
      }
      for (const value of selectable) {
        const option = createEl("option", "", value === original && !options.includes(original) ? `${value} (nilai saat ini)` : value);
        option.value = value;
        select.append(option);
      }
      select.value = drafts.has(field.key) ? drafts.get(field.key) : original;
      select.addEventListener("change", () => {
        onNonSensitiveInput(field.key, select.value, original);
      });
      control = select;
      controlWrap.append(control);
    } else if (field.kind === "textarea" || field.kind === "list") {
      const textarea = createEl("textarea", field.kind === "list" ? "control control-list" : "control");
      textarea.id = controlId;
      textarea.rows = field.kind === "list" ? 2 : 3;
      textarea.spellcheck = false;
      if (typeof field.placeholder === "string") {
        textarea.placeholder = field.placeholder;
      }
      const original = entry.value;
      textarea.value = drafts.has(field.key) ? drafts.get(field.key) : original;
      textarea.addEventListener("input", () => {
        onNonSensitiveInput(field.key, textarea.value, original);
      });
      control = textarea;
      controlWrap.append(control);
    } else if (field.kind === "number") {
      const input = createEl("input", "control");
      input.type = "number";
      input.id = controlId;
      input.inputMode = "decimal";
      input.autocomplete = "off";
      if (typeof field.min === "number") {
        input.min = String(field.min);
      }
      if (typeof field.max === "number") {
        input.max = String(field.max);
      }
      if (typeof field.step === "number") {
        input.step = String(field.step);
      }
      if (typeof field.placeholder === "string") {
        input.placeholder = field.placeholder;
      }
      const original = entry.value;
      input.value = drafts.has(field.key) ? drafts.get(field.key) : original;
      input.addEventListener("input", () => {
        onNonSensitiveInput(field.key, input.value, original);
      });
      control = input;
      controlWrap.append(control);
      const hint = buildRangeHint(field);
      if (hint !== null) {
        controlWrap.append(hint);
      }
    } else {
      const input = createEl("input", "control");
      input.type = "text";
      input.id = controlId;
      input.autocomplete = "off";
      input.spellcheck = false;
      input.setAttribute("autocapitalize", "off");
      if (typeof field.placeholder === "string") {
        input.placeholder = field.placeholder;
      }
      const original = entry.value;
      input.value = drafts.has(field.key) ? drafts.get(field.key) : original;
      input.addEventListener("input", () => {
        onNonSensitiveInput(field.key, input.value, original);
      });
      control = input;
      controlWrap.append(control);
    }

    control.setAttribute("aria-describedby", `${descId} ${statusId}`);
    const statusEl = createEl("p", "field-status");
    statusEl.id = statusId;
    statusEl.setAttribute("aria-live", "polite");
    controlWrap.append(statusEl);

    fieldEl.append(info, controlWrap);
    fieldRefs.set(field.key, {
      fieldEl,
      statusEl,
      sensitive,
      label: field.label,
      toggleButton,
      clearButton,
    });
    updateFieldPresentation(field.key);

    const haystack = [
      field.key,
      field.label,
      field.description,
      typeof field.provider === "string" ? field.provider : "",
      group.title,
      group.description,
    ]
      .join(" ")
      .toLowerCase();

    return { fieldEl, haystack, field };
  }

  function renderContent() {
    elements.sections.replaceChildren();
    fieldRefs.clear();
    sectionRefs.clear();
    if (snapshot === null) {
      return;
    }

    const fieldsByGroup = new Map();
    for (const group of snapshot.groups) {
      fieldsByGroup.set(group.id, []);
    }
    for (const field of snapshot.fields) {
      const groupId = fieldsByGroup.has(field.group) ? field.group : "other";
      const list = fieldsByGroup.get(groupId);
      if (list === undefined) {
        continue;
      }
      list.push(field);
    }

    for (const group of snapshot.groups) {
      const groupFields = fieldsByGroup.get(group.id) ?? [];
      if (groupFields.length === 0) {
        continue;
      }

      const section = createEl("section", "config-section");
      section.dataset.group = group.id;
      const titleId = `group-title-${group.id}`;
      section.setAttribute("aria-labelledby", titleId);

      const header = createEl("div", "section-header");
      const headerText = createEl("div", "section-copy");
      const headingRow = createEl("div", "section-heading");
      const accentDot = createEl("span", "section-dot");
      accentDot.setAttribute("aria-hidden", "true");
      const heading = createEl("h2", "", group.title);
      heading.id = titleId;
      headingRow.append(accentDot, heading);
      headerText.append(headingRow, createEl("p", "section-description", group.description));
      const countEl = createEl("span", "section-count", `${groupFields.length} pengaturan`);
      header.append(headerText, countEl);

      const fieldsWrap = createEl("div", "section-fields");
      const refs = [];
      for (const field of groupFields) {
        const built = buildField(field, group);
        refs.push(built);
        fieldsWrap.append(built.fieldEl);
      }

      section.append(header, fieldsWrap);
      elements.sections.append(section);
      sectionRefs.set(group.id, { section, countEl, refs, total: groupFields.length });
    }

    applyFilters();
  }

  function renderNav() {
    elements.groupNav.replaceChildren();
    if (snapshot === null) {
      return;
    }
    const groupsWithFields = new Set(snapshot.fields.map((field) => field.group));

    const allButton = createEl("button", "nav-item");
    allButton.type = "button";
    allButton.dataset.group = "all";
    allButton.append(createEl("span", "", "Semua pengaturan"), createEl("span", "nav-count", String(snapshot.entries.length)));
    allButton.addEventListener("click", () => selectGroup("all"));
    elements.groupNav.append(allButton);

    for (const group of snapshot.groups) {
      if (!groupsWithFields.has(group.id)) {
        continue;
      }
      const count = snapshot.fields.filter((field) => field.group === group.id).length;
      const button = createEl("button", "nav-item");
      button.type = "button";
      button.dataset.group = group.id;
      button.append(createEl("span", "", group.title), createEl("span", "nav-count", String(count)));
      button.addEventListener("click", () => selectGroup(group.id));
      elements.groupNav.append(button);
    }
    updateNavState();
  }

  function selectGroup(groupId) {
    activeGroup = groupId;
    updateNavState();
    applyFilters();
  }

  function updateNavState() {
    const buttons = elements.groupNav.querySelectorAll(".nav-item");
    for (const button of buttons) {
      if (button.dataset.group === activeGroup) {
        button.setAttribute("aria-current", "true");
      } else {
        button.removeAttribute("aria-current");
      }
    }
  }

  function applyFilters() {
    if (snapshot === null) {
      return;
    }
    const normalizedQuery = query.trim().toLowerCase();
    let totalVisible = 0;
    let visibleSections = 0;

    for (const info of sectionRefs.values()) {
      let visibleInSection = 0;
      for (const ref of info.refs) {
        const inGroup = activeGroup === "all" || ref.field.group === activeGroup;
        const matchesQuery = normalizedQuery === "" || ref.haystack.includes(normalizedQuery);
        const visible = inGroup && matchesQuery;
        ref.fieldEl.hidden = !visible;
        if (visible) {
          visibleInSection += 1;
        }
      }
      const sectionVisible = visibleInSection > 0;
      info.section.hidden = !sectionVisible;
      info.countEl.textContent = visibleInSection === info.total
        ? `${info.total} pengaturan`
        : `${visibleInSection} dari ${info.total} pengaturan`;
      totalVisible += visibleInSection;
      if (sectionVisible) {
        visibleSections += 1;
      }
    }

    elements.sections.hidden = totalVisible === 0;
    elements.stateEmpty.hidden = totalVisible !== 0;

    const groupTitle = activeGroup === "all" ? "" : (groupsById.get(activeGroup)?.title ?? "");
    if (totalVisible === 0) {
      if (normalizedQuery !== "") {
        elements.searchSummary.textContent = `Tidak ada pengaturan yang cocok dengan “${query.trim()}”${groupTitle !== "" ? ` di ${groupTitle}` : ""}.`;
      } else {
        elements.searchSummary.textContent = `Belum ada pengaturan${groupTitle !== "" ? ` di ${groupTitle}` : ""}.`;
      }
      return;
    }
    if (normalizedQuery !== "") {
      elements.searchSummary.textContent = `Menampilkan ${totalVisible} dari ${snapshot.fields.length} pengaturan untuk “${query.trim()}”${groupTitle !== "" ? ` di ${groupTitle}` : ""}.`;
    } else if (activeGroup !== "all") {
      elements.searchSummary.textContent = `Menampilkan ${totalVisible} pengaturan di ${groupTitle}.`;
    } else {
      elements.searchSummary.textContent = `${totalVisible} pengaturan dalam ${visibleSections} kelompok.`;
    }
  }

  function setSnapshot(next) {
    snapshot = next;
    entriesByKey = new Map(next.entries.filter(isRecord).map((entry) => [entry.key, entry]));
    groupsById = new Map(next.groups.filter(isRecord).map((group) => [group.id, group]));
    if (activeGroup !== "all" && !groupsById.has(activeGroup)) {
      activeGroup = "all";
    }
    renderNav();
    renderContent();
    updateTally();
  }

  async function loadSnapshot(options = {}) {
    const { initial = false, clearDrafts = false, toastOnSuccess = false } = options;
    if (loading) {
      return;
    }
    loading = true;
    elements.refreshButton.disabled = true;
    elements.retryButton.disabled = true;
    if (initial) {
      setConnection("loading");
      elements.stateLoading.hidden = false;
      elements.stateError.hidden = true;
      elements.content.hidden = true;
    }
    try {
      const next = await requestSnapshot();
      if (clearDrafts) {
        drafts.clear();
        lastErrors.clear();
      }
      setSnapshot(next);
      setConnection("ok");
      elements.stateLoading.hidden = true;
      elements.stateError.hidden = true;
      elements.content.hidden = false;
      updateDock();
      void refreshObservability();
      if (toastOnSuccess) {
        showToast("Konfigurasi dimuat ulang.", "success");
      }
    } catch (error) {
      const message = describeError(error);
      setConnection("error");
      if (snapshot === null) {
        elements.stateLoading.hidden = true;
        elements.content.hidden = true;
        elements.stateError.hidden = false;
        elements.errorMessage.textContent = message;
      } else {
        showToast(`Gagal memuat ulang: ${message}`, "error");
      }
    } finally {
      loading = false;
      elements.refreshButton.disabled = false;
      elements.retryButton.disabled = false;
    }
  }

  async function saveChanges() {
    if (saving || drafts.size === 0) {
      return;
    }
    saving = true;
    updateDock();
    const updates = Array.from(drafts.entries()).map(([key, value]) => ({ key, value }));
    try {
      const response = await fetch("/api/config", {
        method: "PUT",
        headers: {
          "content-type": "application/json",
          accept: "application/json",
        },
        body: JSON.stringify({ updates }),
      });
      if (!response.ok) {
        throw new Error(await readErrorDetail(response));
      }
      let payload;
      try {
        payload = await response.json();
      } catch {
        throw new Error("Respons simpan dari daemon bukan JSON yang valid");
      }
      if (!isRecord(payload) || !Array.isArray(payload.results)) {
        throw new Error("Respons simpan dari daemon tidak valid");
      }

      let okCount = 0;
      let failCount = 0;
      for (const raw of payload.results) {
        if (!isRecord(raw) || typeof raw.key !== "string") {
          continue;
        }
        if (raw.ok === true) {
          okCount += 1;
          drafts.delete(raw.key);
          lastErrors.delete(raw.key);
        } else {
          failCount += 1;
          const detail = typeof raw.error === "string" && raw.error.trim() !== ""
            ? raw.error.trim()
            : "Gagal disimpan";
          lastErrors.set(raw.key, detail);
        }
      }

      let refreshError = null;
      try {
        const next = await requestSnapshot();
        setSnapshot(next);
        setConnection("ok");
      } catch (error) {
        refreshError = error;
        setConnection("error");
        updateAllFieldPresentations();
      }

      if (refreshError !== null) {
        showToast(
          `${okCount} perubahan terkirim, tetapi gagal memuat ulang konfigurasi: ${describeError(refreshError)}`,
          "error",
        );
      } else if (failCount === 0) {
        showToast(`${okCount} perubahan tersimpan.`, "success");
      } else if (okCount > 0) {
        showToast(`${okCount} berhasil, ${failCount} gagal. Periksa pesan di kolom.`, "error");
      } else {
        showToast("Tidak ada perubahan yang tersimpan. Periksa pesan di kolom.", "error");
      }
    } catch (error) {
      showToast(`Gagal menyimpan: ${describeError(error)}`, "error");
    } finally {
      saving = false;
      updateDock();
    }
  }

  function discardChanges() {
    if (saving || drafts.size === 0) {
      return;
    }
    drafts.clear();
    lastErrors.clear();
    renderContent();
    updateDock();
    showToast("Perubahan dibuang.", "info");
  }

  async function refreshInBackground() {
    try {
      const next = await requestSnapshot();
      if (snapshot === null || JSON.stringify(next.entries) !== JSON.stringify(snapshot.entries)) {
        setSnapshot(next);
      }
      setConnection("ok");
      void refreshObservability();
    } catch {
      setConnection("error");
    }
  }

  elements.refreshButton.addEventListener("click", () => {
    if (loading) {
      return;
    }
    if (drafts.size > 0) {
      const confirmed = window.confirm(
        `Ada ${drafts.size} perubahan yang belum disimpan. Muat ulang dan buang perubahan?`,
      );
      if (!confirmed) {
        return;
      }
    }
    void loadSnapshot({
      initial: snapshot === null,
      clearDrafts: true,
      toastOnSuccess: true,
    });
  });

  elements.retryButton.addEventListener("click", () => {
    void loadSnapshot({ initial: true });
  });

  elements.discardButton.addEventListener("click", discardChanges);
  elements.saveButton.addEventListener("click", () => {
    void saveChanges();
  });

  elements.searchInput.addEventListener("input", () => {
    query = elements.searchInput.value;
    applyFilters();
  });

  document.addEventListener("keydown", (event) => {
    const target = event.target;
    const typing = target instanceof HTMLElement && (
      target.tagName === "INPUT" ||
      target.tagName === "TEXTAREA" ||
      target.tagName === "SELECT" ||
      target.isContentEditable
    );

    if (event.key === "/" && !typing && !event.metaKey && !event.ctrlKey && !event.altKey) {
      event.preventDefault();
      elements.searchInput.focus();
      elements.searchInput.select();
      return;
    }
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "s") {
      if (drafts.size > 0 && !saving) {
        event.preventDefault();
        void saveChanges();
      }
      return;
    }
    if (event.key === "Escape" && target === elements.searchInput) {
      if (elements.searchInput.value !== "") {
        elements.searchInput.value = "";
        query = "";
        applyFilters();
      }
      elements.searchInput.blur();
    }
  });

  window.addEventListener("beforeunload", (event) => {
    if (drafts.size === 0) {
      return;
    }
    event.preventDefault();
    event.returnValue = "";
  });

  window.setInterval(() => {
    if (
      document.visibilityState !== "visible" ||
      snapshot === null ||
      drafts.size > 0 ||
      saving ||
      loading
    ) {
      return;
    }
    const active = document.activeElement;
    if (
      active instanceof HTMLElement &&
      (active.tagName === "INPUT" || active.tagName === "TEXTAREA" || active.tagName === "SELECT")
    ) {
      return;
    }
    void refreshInBackground();
  }, 20000);

  updateDock();
  void loadSnapshot({ initial: true });
})();
