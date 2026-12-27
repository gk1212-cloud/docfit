(() => {
  const $ = (id) => document.getElementById(id);

  let allPresets = [];
  let categories = [];
  let activePreset = null;
  let files = [];
  let lastResult = null;
  let beforeObjectURL = null;

  async function init() {
    try {
      const res = await fetch("/api/presets");
      const data = await res.json();
      allPresets = data.presets || [];
      categories = data.categories || [];
      renderPresets("");
    } catch (e) {
      showStatus("Failed to load built-in presets: " + e.message, "error");
    }

    $("presetSearch").addEventListener("input", (e) => renderPresets(e.target.value));
    $("browseBtn").addEventListener("click", (e) => { e.stopPropagation(); $("fileInput").click(); });
    $("dropzone").addEventListener("click", () => $("fileInput").click());
    $("fileInput").addEventListener("change", (e) => addFiles(e.target.files));

    $("dropzone").addEventListener("dragover", (e) => {
      e.preventDefault();
      $("dropzone").classList.add("dragover");
    });
    $("dropzone").addEventListener("dragleave", () => $("dropzone").classList.remove("dragover"));
    $("dropzone").addEventListener("drop", (e) => {
      e.preventDefault();
      $("dropzone").classList.remove("dragover");
      addFiles(e.dataTransfer.files);
    });

    $("fitBtn").addEventListener("click", runFit);
    $("mergeBtn").addEventListener("click", runMerge);
    $("downloadBtn").addEventListener("click", downloadResult);
  }

  function renderPresets(query) {
    const q = query.trim().toLowerCase();
    const list = $("presetList");
    list.innerHTML = "";
    for (const cat of categories) {
      const items = allPresets.filter((p) => {
        if (p.category !== cat) return false;
        if (!q) return true;
        return (p.id + " " + p.name + " " + p.description + " " + cat).toLowerCase().includes(q);
      });
      if (!items.length) continue;
      const group = document.createElement("div");
      const title = document.createElement("div");
      title.className = "cat-title";
      title.textContent = cat;
      group.appendChild(title);
      for (const p of items) {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "preset-item" + (activePreset && activePreset.id === p.id ? " active" : "");
        const parts = [p.format.toUpperCase()];
        if (p.width && p.height) parts.push(`${p.width}×${p.height}`);
        if (p.min_kb && p.max_kb) parts.push(`${p.min_kb}–${p.max_kb} KB`);
        else if (p.max_kb) parts.push(`≤${p.max_kb} KB`);
        if (p.dpi) parts.push(`${p.dpi} DPI`);
        btn.innerHTML = `<span class="pname">${esc(p.name)}</span><span class="pmeta">${esc(parts.join(" • "))}</span>`;
        btn.addEventListener("click", () => applyPreset(p));
        group.appendChild(btn);
      }
      list.appendChild(group);
    }
  }

  function applyPreset(p) {
    activePreset = p;
    $("activePresetName").textContent = p.name;
    $("activePresetDesc").textContent = p.description + (p.note ? " — " + p.note : "");
    $("optFormat").value = p.format || "auto";
    $("optMinKB").value = p.min_kb || "";
    $("optMaxKB").value = p.max_kb || "";
    $("optWidth").value = p.width || p.max_width || "";
    $("optHeight").value = p.height || p.max_height || "";
    $("optDPI").value = p.dpi || 200;
    $("optFitMode").value = p.fit_mode || "cover";
    $("optPageSize").value = p.page_size || "a4";
    $("optStrip").checked = p.strip_metadata !== false;
    $("optSig").checked = !!p.enhance_signature;
    $("optGray").checked = !!p.grayscale;
    renderPresets($("presetSearch").value);
  }

  function addFiles(fileList) {
    for (const f of Array.from(fileList)) {
      files.push(f);
    }
    $("fileInput").value = "";
    renderQueue();
  }

  function renderQueue() {
    const q = $("fileQueue");
    q.innerHTML = "";
    files.forEach((f, idx) => {
      const chip = document.createElement("span");
      chip.className = "file-chip";
      chip.innerHTML = `${esc(f.name)} (${fmtBytes(f.size)}) <button type="button" title="Remove">×</button>`;
      chip.querySelector("button").addEventListener("click", (e) => {
        e.stopPropagation();
        files.splice(idx, 1);
        renderQueue();
      });
      q.appendChild(chip);
    });
    $("fitBtn").disabled = files.length === 0;
    $("mergeBtn").hidden = files.length < 2;
  }

  function buildForm(fd) {
    const fmt = $("optFormat").value;
    fd.append("format", fmt);
    if ($("optMinKB").value) fd.append("min_kb", $("optMinKB").value);
    if ($("optMaxKB").value) fd.append("max_kb", $("optMaxKB").value);
    const w = $("optWidth").value;
    const h = $("optHeight").value;
    if (activePreset && !activePreset.width && activePreset.max_width && w == activePreset.max_width) {
      fd.append("max_width", w);
      fd.append("max_height", h);
    } else {
      if (w) fd.append("width", w);
      if (h) fd.append("height", h);
    }
    fd.append("dpi", $("optDPI").value || "200");
    fd.append("fit_mode", $("optFitMode").value);
    fd.append("page_size", $("optPageSize").value);
    fd.append("strip_metadata", $("optStrip").checked ? "true" : "false");
    fd.append("enhance_signature", $("optSig").checked ? "true" : "false");
    fd.append("grayscale", $("optGray").checked ? "true" : "false");
    fd.append("allow_downscale", $("optDownscale").checked ? "true" : "false");
  }

  async function runFit() {
    if (!files.length) return;
    hideStatus();
    $("fitBtn").disabled = true;
    $("fitBtn").textContent = "Processing...";
    try {
      const fd = new FormData();
      fd.append("file", files[0]);
      buildForm(fd);
      const res = await fetch("/api/fit", { method: "POST", body: fd });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || "Processing failed");
      showResult(data, files[0]);
    } catch (e) {
      showStatus(e.message, "error");
    } finally {
      $("fitBtn").disabled = files.length === 0;
      $("fitBtn").textContent = "Format Document";
    }
  }

  async function runMerge() {
    if (files.length < 2) return;
    hideStatus();
    $("mergeBtn").disabled = true;
    $("mergeBtn").textContent = "Merging...";
    try {
      const fd = new FormData();
      files.forEach((f) => fd.append("files", f));
      buildForm(fd);
      const res = await fetch("/api/merge", { method: "POST", body: fd });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || "Merge failed");
      showResult(data, null);
    } catch (e) {
      showStatus(e.message, "error");
    } finally {
      $("mergeBtn").disabled = false;
      $("mergeBtn").textContent = "Merge to PDF";
    }
  }

  function showResult(data, origFile) {
    lastResult = data;
    $("resultCard").hidden = false;
    $("resultTitle").textContent = data.filename;
    const badge = $("resultBadge");
    if (data.in_range) {
      badge.className = "badge ok";
      badge.textContent = data.padded ? "In Range (padded)" : "In Range";
    } else {
      badge.className = "badge warn";
      badge.textContent = "Check Warning";
    }
    if (data.warning) showStatus(data.warning, "warn");

    $("statBefore").textContent = fmtBytes(data.before_size);
    $("statAfter").textContent = fmtBytes(data.after_size);
    const pct = data.before_size > 0 ? Math.round(((data.after_size - data.before_size) / data.before_size) * 100) : 0;
    $("statDelta").textContent = (pct > 0 ? "+" : "") + pct + "%";
    if (data.format === "pdf") {
      $("statDims").textContent = `PDF • ${data.pages || 1} page${(data.pages || 1) > 1 ? "s" : ""}`;
    } else {
      $("statDims").textContent = `${data.width}×${data.height} px @ ${data.dpi} DPI`;
    }
    $("statLeaks").textContent = data.leaks_wiped > 0 ? `${data.leaks_wiped} removed` : "Clean (0 found)";

    const leaksPanel = $("leaksPanel");
    if (data.before_leaks && data.before_leaks.length > 0) {
      leaksPanel.hidden = false;
      leaksPanel.textContent = "Removed metadata: " + data.before_leaks.join(" • ");
    } else {
      leaksPanel.hidden = true;
    }

    const beforeStage = $("beforePreview");
    beforeStage.innerHTML = "";
    if (beforeObjectURL) { URL.revokeObjectURL(beforeObjectURL); beforeObjectURL = null; }
    if (origFile && origFile.type.startsWith("image/")) {
      beforeObjectURL = URL.createObjectURL(origFile);
      const img = document.createElement("img");
      img.src = beforeObjectURL;
      beforeStage.appendChild(img);
    } else if (origFile) {
      beforeStage.innerHTML = `<div class="pdf-note">Original PDF<br>${esc(origFile.name)} (${fmtBytes(origFile.size)})</div>`;
    } else {
      beforeStage.innerHTML = `<div class="pdf-note">${files.length} files combined (${fmtBytes(data.before_size)} total)</div>`;
    }

    const afterStage = $("afterPreview");
    afterStage.innerHTML = "";
    if (data.format === "pdf") {
      afterStage.innerHTML = `<div class="pdf-note">Ready PDF • ${data.pages || 1} page(s) • ${fmtBytes(data.after_size)}${data.quality ? ` • JPEG q=${data.quality}` : ""}<br><br>Click <strong>Download</strong> to save locally.</div>`;
    } else {
      const img = document.createElement("img");
      img.src = `data:${data.mime_type};base64,${data.data_base64}`;
      afterStage.appendChild(img);
    }
  }

  function downloadResult() {
    if (!lastResult) return;
    const bin = atob(lastResult.data_base64);
    const bytes = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
    const blob = new Blob([bytes], { type: lastResult.mime_type });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = lastResult.filename;
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  function showStatus(msg, kind) {
    const bar = $("statusBar");
    bar.hidden = false;
    bar.className = "status-bar " + (kind || "");
    bar.textContent = msg;
  }
  function hideStatus() { $("statusBar").hidden = true; }

  function fmtBytes(b) {
    if (b < 1024) return b + " B";
    if (b < 1024 * 1024) return (b / 1024).toFixed(1) + " KB";
    return (b / (1024 * 1024)).toFixed(2) + " MB";
  }
  function esc(s) {
    return String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  }

  init();
})();
