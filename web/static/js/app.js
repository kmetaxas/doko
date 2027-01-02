/* =========================================================================
   Doko Web UI — client
   Single-page app with hash routing. Vanilla JS, no dependencies.
   ========================================================================= */
(function () {
  "use strict";

  /* ------------------------------------------------------------------ *
   * Status metadata (tone + label). Tone drives color; label guarantees
   * status is never conveyed by color alone.
   * ------------------------------------------------------------------ */
  const BATCH_STATUS = {
    collecting: { label: "Collecting", tone: "neutral", progress: true },
    ready_for_analysis: { label: "Ready for analysis", tone: "accent" },
    analyzing: { label: "Analyzing", tone: "info", progress: true },
    awaiting_review: { label: "Awaiting review", tone: "warning" },
    approved: { label: "Approved", tone: "positive" },
    filed: { label: "Filed", tone: "positive" },
  };

  const DOC_STATUS = {
    ready: { label: "Ready", tone: "positive" },
    needs_review: { label: "Needs review", tone: "warning" },
    filed: { label: "Filed", tone: "positive" },
    pending: { label: "Pending", tone: "neutral" },
    failed: { label: "Failed", tone: "error" },
  };

  /* ------------------------------------------------------------------ *
   * State
   * ------------------------------------------------------------------ */
  const state = {
    sourcesById: new Map(), // id -> name
    entitiesById: new Map(), // id -> name
  };

  /* ------------------------------------------------------------------ *
   * DOM helpers
   * ------------------------------------------------------------------ */
  const $ = (sel, root) => (root || document).querySelector(sel);
  const view = $("#view");
  const toastRegion = $("#toast-region");
  const modalRoot = $("#modal-root");

  function esc(value) {
    if (value == null) return "";
    return String(value)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  function el(tag, attrs, children) {
    const node = document.createElement(tag);
    if (attrs) {
      for (const [k, v] of Object.entries(attrs)) {
        if (k === "class") node.className = v;
        else if (k === "html") node.innerHTML = v;
        else if (k.startsWith("on")) {
          node.addEventListener(k.slice(2).toLowerCase(), v);
        } else if (v !== null && v !== undefined && v !== false) {
          node.setAttribute(k, v === true ? "" : v);
        }
      }
    }
    if (children != null) {
      const kids = Array.isArray(children) ? children : [children];
      for (const kid of kids) {
        if (kid == null) continue;
        node.appendChild(
          typeof kid === "string" ? document.createTextNode(kid) : kid
        );
      }
    }
    return node;
  }

  /* ------------------------------------------------------------------ *
   * API client
   * ------------------------------------------------------------------ */
  async function api(path, options) {
    const res = await fetch("/api" + path, options);
    if (!res.ok) {
      let msg = res.statusText || "Request failed";
      try {
        const body = await res.json();
        if (body && (body.message || body.error)) msg = body.message || body.error;
        else if (typeof body === "string") msg = body;
      } catch (_) {
        /* non-JSON error body */
      }
      throw new Error(msg + " (" + res.status + ")");
    }
    if (res.status === 204) return null;
    return res.json();
  }

  const getJSON = (path) => api(path);

  function postJSON(path) {
    return api(path, { method: "POST" });
  }

  function postJSONBody(path, body) {
    return api(path, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  }

  /* ------------------------------------------------------------------ *
   * Toasts
   * ------------------------------------------------------------------ */
  function toast(message, type) {
    const node = el(
      "div",
      { class: "toast toast--" + (type || "info") },
      message
    );
    toastRegion.appendChild(node);
    setTimeout(() => {
      node.classList.add("toast--leaving");
      node.addEventListener("animationend", () => node.remove(), {
        once: true,
      });
    }, 4200);
  }

  /* ------------------------------------------------------------------ *
   * Modal (for Approve confirmation)
   * ------------------------------------------------------------------ */
  function confirmModal({ title, body, confirmLabel, onConfirm }) {
    let busy = false;
    modalRoot.innerHTML = "";
    modalRoot.hidden = false;

    const backdrop = el("div", { class: "modal-backdrop", onclick: close });
    const confirmBtn = el(
      "button",
      {
        class: "btn btn--danger",
        onclick: async () => {
          if (busy) return;
          busy = true;
          confirmBtn.disabled = true;
          confirmBtn.appendChild(el("span", { class: "spinner" }));
          try {
            await onConfirm();
            close();
          } catch (err) {
            busy = false;
            confirmBtn.disabled = false;
            const spin = confirmBtn.querySelector(".spinner");
            if (spin) spin.remove();
            toast(err.message, "error");
          }
        },
      },
      confirmLabel
    );
    const cancelBtn = el(
      "button",
      { class: "btn btn--ghost", onclick: close },
      "Cancel"
    );

    const modal = el(
      "div",
      { class: "modal", role: "dialog", "aria-modal": "true" },
      [
        el("h2", { class: "modal__title" }, title),
        el("p", { class: "modal__body" }, body),
        el("div", { class: "modal__actions" }, [cancelBtn, confirmBtn]),
      ]
    );

    modalRoot.appendChild(backdrop);
    modalRoot.appendChild(modal);

    function close() {
      modalRoot.hidden = true;
      modalRoot.innerHTML = "";
      document.removeEventListener("keydown", onKey);
    }
    function onKey(e) {
      if (e.key === "Escape") close();
    }
    document.addEventListener("keydown", onKey);
    confirmBtn.focus();
  }

  /* ------------------------------------------------------------------ *
   * Reusable fragments
   * ------------------------------------------------------------------ */
  // fileStatePill renders the availability pill for a filed document's
  // remote file: ok stays silent (the normal case needs no noise), degraded
  // observations warn so users know what an "Open file" click may lead to.
  function fileStatePill(state) {
    const meta = {
      missing: {
        label: "File missing",
        tone: "error",
        title: "The file was not found at the destination when last checked. It may have been moved or deleted outside Doko.",
      },
      inaccessible: {
        label: "Destination unreachable",
        tone: "warning",
        title: "The filing destination could not be reached when last checked. The file may still be there.",
      },
      content_changed: {
        label: "File changed",
        tone: "warning",
        title: "The file changed at the destination after filing. Doko's extracted text may be stale.",
      },
      unknown: {
        label: "Unverified",
        tone: "neutral",
        title: "This document was filed before storage references existed; its file has not been checked.",
      },
    }[state];
    if (!meta) return null;
    return el(
      "span",
      { class: "pill pill--" + meta.tone, title: meta.title },
      [el("span", { class: "pill__dot" }), meta.label]
    );
  }

  function statusPill(meta, key) {
    const cls = ["pill", "pill--" + meta.tone];
    if (meta.progress) cls.push("pill--progress");
    return el(
      "span",
      { class: cls.join(" "), title: key },
      [el("span", { class: "pill__dot" }), meta.label]
    );
  }

  const icons = {
    warn: (size) =>
      el("span", {
        class: "attention__icon",
        html:
          '<svg width="' + (size || 16) + '" height="' + (size || 16) +
          '" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z"/><line x1="12" y1="9" x2="12" y2="13"/><line x1="12" y1="17" x2="12.01" y2="17"/></svg>',
      }),
    chev: () =>
      el("span", {
        class: "cell-muted",
        html:
          '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="9 18 15 12 9 6"/></svg>',
      }),
    doc: () =>
      el("span", {
        class: "empty__icon",
        html:
          '<svg width="44" height="44" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/><line x1="8" y1="13" x2="16" y2="13"/><line x1="8" y1="17" x2="13" y2="17"/></svg>',
      }),
  };

  function loadingState(label) {
    return el("div", { class: "loading-state" }, [
      el("span", { class: "spinner" }),
      el("span", {}, label || "Loading…"),
    ]);
  }

  function errorState(err) {
    return el("div", { class: "error-state" }, [
      el("p", { class: "error-state__msg" }, esc(err.message || String(err))),
      el("button", { class: "btn btn--ghost", onclick: () => route() }, "Retry"),
    ]);
  }

  function emptyState(title, body) {
    return el("div", { class: "empty" }, [
      icons.doc(),
      el("h3", { class: "empty__title" }, title),
      el("p", { class: "empty__body" }, body),
    ]);
  }

  /* ------------------------------------------------------------------ *
   * View: Batches list
   * ------------------------------------------------------------------ */
  async function renderBatches() {
    view.innerHTML = "";
    view.appendChild(
      el("div", { class: "page-head" }, [
        el("h1", { class: "page-head__title" }, "Batches"),
        el(
          "p",
          { class: "page-head__subtitle" },
          "Scanned batches as they move from collection through review to filing."
        ),
      ])
    );
    view.appendChild(loadingState("Loading batches…"));

    let batches;
    try {
      batches = await getJSON("/batches");
      await ensureSources();
    } catch (err) {
      view.innerHTML = "";
      view.appendChild(
        el("div", { class: "page-head" }, [
          el("h1", { class: "page-head__title" }, "Batches"),
        ])
      );
      view.appendChild(errorState(err));
      return;
    }

    view.innerHTML = "";
    view.appendChild(
      el("div", { class: "page-head" }, [
        el("h1", { class: "page-head__title" }, "Batches"),
        el(
          "p",
          { class: "page-head__subtitle" },
          "Scanned batches as they move from collection through review to filing."
        ),
      ])
    );

    if (!batches.length) {
      view.appendChild(
        emptyState(
          "No batches yet",
          "Doko will list scanned batches here once a source begins producing documents. Check your sources or the scanner configuration."
        )
      );
      return;
    }

    const list = el("div", { class: "batch-list" });
    list.appendChild(
      el("div", { class: "batch-list__head" }, [
        el("span", {}, "Batch"),
        el("span", {}, "Status"),
        el("span", {}, "Source"),
        el("span", {}, "Files"),
        el("span", {}, "Notes"),
        el("span", {}, ""),
      ])
    );

    for (const b of batches) {
      const noteCount = (b.notes || []).length;
      const files = b.files != null ? b.files : 0;
      const row = el(
        "div",
        {
          class: "batch-row",
          onclick: () => (location.hash = "#/batches/" + encodeURIComponent(b.id)),
        },
        [
          el("div", { class: "batch-row__id" }, [
            el("span", { class: "batch-row__id-code" }, esc(b.id)),
          ]),
          el("span", { class: "batch-row__status" },
            statusPill(BATCH_STATUS[b.status] || { label: b.status, tone: "neutral" }, b.status)
          ),
          el("span", { class: "batch-row__source" },
            esc(state.sourcesById.get(b.source_id) || b.source_id || "—")
          ),
          el("span", { class: "batch-row__files" },
            files > 0 ? String(files) : "—"
          ),
          el(
            "span",
            { class: "batch-row__notes" + (noteCount ? " has-notes" : "") },
            noteCount
              ? [icons.warn(14), el("span", { class: "notes-count" }, String(noteCount))]
              : [el("span", { class: "cell-empty" }, "—")]
          ),
          el("span", { class: "batch-row__chev" }, icons.chev()),
        ]
      );
      list.appendChild(row);
    }

    view.appendChild(list);
  }

  /* ------------------------------------------------------------------ *
   * View: Batch detail
   * ------------------------------------------------------------------ */
  async function renderBatchDetail(id) {
    view.innerHTML = "";
    view.appendChild(loadingState("Loading batch…"));

    let batch;
    try {
      batch = await getJSON("/batches/" + encodeURIComponent(id));
      await ensureSources();
    } catch (err) {
      view.innerHTML = "";
      view.appendChild(
        el("div", {}, [
          el("button", { class: "btn btn--back", onclick: () => (location.hash = "#/batches") }, "← Batches"),
        ])
      );
      view.appendChild(errorState(err));
      return;
    }

    const meta = BATCH_STATUS[batch.status] || { label: batch.status, tone: "neutral" };
    const notes = batch.notes || [];
    const docs = batch.documents || [];

    view.innerHTML = "";

    view.appendChild(
      el("div", { class: "detail-head" }, [
        el("div", {}, [
          el(
            "button",
            { class: "btn btn--back", onclick: () => (location.hash = "#/batches") },
            "← Batches"
          ),
          el("h1", { class: "detail-head__title", style: "margin-top:14px" }, "Batch"),
          el("div", { class: "detail-head__meta" }, [
            el("span", { class: "meta-id" }, esc(batch.id)),
            el("span", { class: "meta-sep" }, "·"),
            el("span", {},
              esc(state.sourcesById.get(batch.source_id) || batch.source_id || "unknown source")
            ),
            el("span", { class: "meta-sep" }, "·"),
            el("span", {},
              batch.files != null
                ? batch.files + (batch.files === 1 ? " file" : " files")
                : "—"
            ),
          ]),
        ]),
        statusPill(meta, batch.status),
      ])
    );

    // Attention: uncertainty notes
    if (notes.length) {
      const items = notes.map((n) =>
        el("li", { class: "attention__item" }, [
          el("span", { class: "attention__mark" }, "•"),
          el("span", {}, esc(n)),
        ])
      );
      view.appendChild(
        el("section", { class: "attention", "aria-label": "Needs your attention" }, [
          el("div", { class: "attention__head" }, [
            icons.warn(17),
            el("span", { class: "attention__head-label" }, "Needs your attention"),
            el(
              "span",
              { class: "attention__head-count" },
              notes.length === 1 ? "1 note" : notes.length + " notes"
            ),
          ]),
          el("ul", { class: "attention__list" }, items),
        ])
      );
    }

    // Scanned files ingested into this batch, visible before analysis so
    // the user knows what is about to be analyzed.
    const filesSection = buildFilesSection(batch);
    if (filesSection) view.appendChild(filesSection);

    // Documents
    view.appendChild(
      el(
        "div",
        { class: "section-label" },
        [
          "Documents",
          el("span", { class: "section-label__count" }, docs.length + " total"),
        ]
      )
    );

    if (!docs.length) {
      const hint =
        batch.status === "collecting"
          ? (batch.files > 0
              ? batch.files + (batch.files === 1 ? " file" : " files") + " ingested. Finish the batch to analyze them into documents."
              : "This batch is still collecting pages. No documents have been reconstructed yet.")
          : "No documents have been reconstructed for this batch.";
      view.appendChild(
        emptyState("No documents", hint)
      );
    } else {
      view.appendChild(buildDocTable(docs, batch));
    }

    // Actions
    view.appendChild(buildActionBar(batch));
  }

  // buildFilesSection lists the source file names ingested into the batch.
  // Names come from the batch's own records, so they survive even after the
  // source (and its ingestion history) is removed. Older batches may have no
  // names recorded, in which case only the count is shown.
  function buildFilesSection(batch) {
    const names = batch.file_names || [];
    const files = batch.files != null ? batch.files : names.length;
    if (files <= 0 && !names.length) return null;

    const section = el("div", {});

    section.appendChild(
      el("div", { class: "section-label" }, [
        "Scanned files",
        el("span", { class: "section-label__count" }, files + " total"),
      ])
    );

    if (!names.length) {
      section.appendChild(
        el("p", { class: "cell-muted" },
          files + (files === 1 ? " file" : " files") +
          " ingested, but their names were recorded before this feature existed."
        )
      );
      return section;
    }

    const list = el("div", { class: "def-list" });
    for (const raw of names) {
      const name = raw || "(name unavailable)";
      const slash = name.lastIndexOf("/");
      const base = slash === -1 ? name : name.slice(slash + 1);
      const dir = slash === -1 ? "" : name.slice(0, slash);
      const primary = el("div", { class: "def-row__primary" }, esc(base));
      if (dir) {
        primary.appendChild(
          el("span", { class: "def-row__secondary", style: "margin-left:10px" }, esc(dir + "/"))
        );
      }
      list.appendChild(el("div", { class: "def-row" }, primary));
    }
    section.appendChild(list);
    return section;
  }

  function buildDocTable(docs, batch) {
    const batchId = batch.id;
    const batchStatus = batch.status;
    const table = el("table", { class: "doc-table" });
    const thead = el("thead", {}, [
      el("tr", {}, [
        el("th", {}, "Title"),
        el("th", {}, "Type"),
        el("th", {}, "Entity"),
        el("th", {}, "Date"),
        el("th", {}, "Issuer"),
        el("th", { class: "col-pages" }, "Pages"),
        el("th", {}, "Status"),
      ]),
    ]);
    const tbody = el("tbody");

    for (const d of docs) {
      const meta =
        d.status === "ready" && batchStatus === "approved"
          ? { label: "Pending filing", tone: "info" }
          : DOC_STATUS[d.status] || { label: d.status, tone: "neutral" };
      const needs = d.status === "needs_review";
      const filed = d.status === "filed";
      const row = el("tr", {
        class: needs ? "doc--needs_review" : "",
      });

      const cell = (label, valueHtml, subHtml) => {
        const td = el("td", { "data-label": label });
        td.appendChild(el("div", { class: "cell-value", html: valueHtml }));
        if (subHtml) td.appendChild(el("div", { class: "cell-sub", html: subHtml }));
        return td;
      };

      row.appendChild(
        cell(
          "Title",
          '<span class="cell-title">' + esc(d.title || "Untitled") + "</span>",
          d.description ? esc(d.description) : null
        )
      );
      row.appendChild(
        cell(
          "Type",
          d.document_type
            ? '<span class="cell-mono">' + esc(d.document_type) + "</span>"
            : '<span class="cell-empty">—</span>'
        )
      );
      const categoryLabel = d.category_path || d.category || "";
      row.appendChild(
        cell(
          "Entity",
          d.entity
            ? '<span class="cell-mono">' + esc(d.entity) + "</span>"
            : '<span class="cell-empty">—</span>',
          categoryLabel ? '<span class="cell-sub">' + esc(categoryLabel) + "</span>" : null
        )
      );
      row.appendChild(
        cell(
          "Date",
          d.date ? '<span class="cell-mono">' + esc(d.date) + "</span>" : '<span class="cell-empty">—</span>'
        )
      );
      row.appendChild(
        cell(
          "Issuer",
          d.issuer ? esc(d.issuer) : '<span class="cell-empty">—</span>'
        )
      );
      row.appendChild(
        cell("Pages", '<span class="cell-mono">' + (d.pages != null ? d.pages : "—") + "</span>")
      );
      const tdStatus = el("td", { "data-label": "Status" });
      const statusWrap = el("div", { class: "cell-value cell-value--stack" });
      statusWrap.appendChild(statusPill(meta, d.status));
      if (needs) {
        statusWrap.appendChild(
          el(
            "button",
            {
              class: "btn btn--attention btn--review",
              type: "button",
              onclick: () => openReview(d, batchId),
            },
            "Review"
          )
        );
      } else if (!filed) {
        statusWrap.appendChild(
          el(
            "button",
            {
              class: "btn btn--ghost btn--review",
              type: "button",
              onclick: () => openReview(d, batchId),
            },
            "Edit"
          )
        );
      }
      if (!filed) {
        statusWrap.appendChild(
          el(
            "button",
            {
              class: "btn btn--discard",
              type: "button",
              onclick: () => discardDocument(d, () => renderBatchDetail(batchId)),
            },
            "Discard"
          )
        );
      }
      tdStatus.appendChild(statusWrap);
      row.appendChild(tdStatus);

      tbody.appendChild(row);
    }

    table.appendChild(thead);
    table.appendChild(tbody);
    return table;
  }

  function buildActionBar(batch) {
    const bar = el("div", { class: "action-bar" });

    if (batch.status === "collecting") {
      bar.appendChild(
        el("span", { class: "action-bar__hint" }, "Pages are still being collected. Finish to stop collection and prepare for analysis.")
      );
      bar.appendChild(
        el(
          "button",
          { class: "btn btn--primary", onclick: (e) => doFinish(batch.id, e.currentTarget) },
          "Finish batch"
        )
      );
    } else if (batch.status === "ready_for_analysis") {
      bar.appendChild(
        el("span", { class: "action-bar__hint" }, "This batch is ready to be analyzed — reconstructed, paired, grouped and classified.")
      );
      bar.appendChild(
        el(
          "button",
          { class: "btn btn--primary", onclick: (e) => doAnalyze(batch.id, e.currentTarget) },
          "Analyze"
        )
      );
    } else if (batch.status === "analyzing") {
      bar.appendChild(
        el("span", { class: "action-bar__hint" }, [
          el("span", { class: "spinner", style: "width:14px;height:14px;margin-right:8px;vertical-align:-2px" }),
          "Analysis in progress…",
        ])
      );
    } else if (batch.status === "awaiting_review") {
      bar.appendChild(
        el("span", { class: "action-bar__hint" }, "Review the documents above, then approve to file them.")
      );
      bar.appendChild(
        el(
          "button",
          { class: "btn btn--primary", onclick: () => confirmApprove(batch) },
          "Approve & file"
        )
      );
    } else if (batch.status === "approved") {
      const ready = (batch.documents || []).filter(
        (d) => d.status === "ready"
      ).length;
      if (ready > 0) {
        bar.appendChild(
          el(
            "span",
            { class: "action-bar__hint" },
            ready +
              (ready === 1 ? " document" : " documents") +
              " reviewed and ready, but not yet filed."
          )
        );
        bar.appendChild(
          el(
            "button",
            {
              class: "btn btn--primary",
              onclick: (e) => doFileRemaining(batch.id, e.currentTarget),
            },
            "File " + ready + (ready === 1 ? " document" : " documents")
          )
        );
      } else {
        bar.appendChild(
          el("span", { class: "action-bar__hint" }, "This batch has been approved and its documents filed.")
        );
      }
    } else if (batch.status === "filed") {
      bar.appendChild(
        el("span", { class: "action-bar__hint" }, "This batch has been filed.")
      );
    } else {
      bar.appendChild(
        el("span", { class: "action-bar__hint" }, "No actions available for this batch.")
      );
    }

    return bar;
  }

  /* ------------------------------------------------------------------ *
   * Batch actions
   * ------------------------------------------------------------------ */
  async function doFinish(id, btn) {
    setBusy(btn, true, "Finishing…");
    try {
      const res = await postJSON("/batches/" + encodeURIComponent(id) + "/finish");
      toast("Batch marked ready for analysis.", "success");
      await renderBatchDetail(id);
    } catch (err) {
      setBusy(btn, false);
      toast(err.message, "error");
    }
  }

  async function doAnalyze(id, btn) {
    setBusy(btn, true, "Analyzing…");
    try {
      const res = await postJSON("/batches/" + encodeURIComponent(id) + "/analyze");
      const extra =
        res.uncertain && res.uncertain.length
          ? " " + res.uncertain.length + " item(s) flagged for review."
          : "";
      toast("Analyzed " + res.documents + " document(s)." + extra, "success");
      await renderBatchDetail(id);
    } catch (err) {
      setBusy(btn, false);
      toast(err.message, "error");
    }
  }

  function confirmApprove(batch) {
    const needsReview = (batch.documents || []).filter(
      (d) => d.status === "needs_review"
    ).length;
    const body =
      needsReview > 0
        ? needsReview +
          (needsReview === 1
            ? " document still needs review and will not be filed."
            : " documents still need review and will not be filed.") +
          " Approve to file the remaining ready documents."
        : "Approve this batch to file its documents into the folder tree. This cannot be undone.";
    confirmModal({
      title: "Approve & file batch?",
      body: body,
      confirmLabel: "Approve & file",
      onConfirm: () => doApprove(batch.id),
    });
  }

  async function doApprove(id) {
    try {
      const res = await postJSON("/batches/" + encodeURIComponent(id) + "/approve");
      const extra =
        res.skipped_no_owner > 0
          ? " — " + res.skipped_no_owner + " have no owner"
          : "";
      const noPages =
        res.skipped_no_pages > 0
          ? " — " + res.skipped_no_pages + " have no pages"
          : "";
      const failed = res.failed > 0 ? " — " + res.failed + " failed" : "";
      const conflicts =
        res.conflicts > 0 ? " — " + res.conflicts + " conflict(s)" : "";
      const tone =
        res.failed > 0 || res.conflicts > 0 ? "error" : "success";
      toast(
        "Filed " + res.filed + " · Skipped " + res.skipped + extra + noPages + failed + conflicts,
        tone
      );
      await renderBatchDetail(id);
    } catch (err) {
      throw err; // handled by modal
    }
  }

  async function doFileRemaining(id, btn) {
    setBusy(btn, true, "Filing…");
    try {
      const res = await postJSON("/batches/" + encodeURIComponent(id) + "/approve");
      const extra =
        res.skipped_no_owner > 0
          ? " — " + res.skipped_no_owner + " have no owner"
          : "";
      const noPages =
        res.skipped_no_pages > 0
          ? " — " + res.skipped_no_pages + " have no pages"
          : "";
      const failed = res.failed > 0 ? " — " + res.failed + " failed" : "";
      const conflicts =
        res.conflicts > 0 ? " — " + res.conflicts + " conflict(s)" : "";
      const tone =
        res.failed > 0 || res.conflicts > 0 ? "error" : "success";
      toast(
        "Filed " + res.filed + " · Skipped " + res.skipped + extra + noPages + failed + conflicts,
        tone
      );
      await renderBatchDetail(id);
    } catch (err) {
      setBusy(btn, false);
      toast(err.message, "error");
    }
  }

  async function doIngest(id, btn) {
    setBusy(btn, true, "Ingesting…");
    try {
      const res = await postJSON("/sources/" + encodeURIComponent(id) + "/ingest");
      const msg =
        res.ingested === 0
          ? "No new files"
          : "Ingested " + res.ingested + " of " + res.scanned + " file" +
            (res.scanned === 1 ? "" : "s");
      toast(msg, res.ingested === 0 ? "info" : "success");
    } catch (err) {
      toast(err.message, "error");
    } finally {
      setBusy(btn, false);
    }
  }

  function confirmRemoveSource(s) {
    const label = s.name || s.id;
    confirmModal({
      title: "Remove source?",
      body:
        "Remove “" + label + "” (" + (s.path || "") + ")? " +
        "Its ingestion history will be deleted, but existing batches and documents are kept. This cannot be undone.",
      confirmLabel: "Remove",
      onConfirm: () => doRemoveSource(s.id),
    });
  }

  async function doRemoveSource(id) {
    await api("/sources/" + encodeURIComponent(id), { method: "DELETE" });
    toast("Source removed.", "success");
    await renderSources();
  }

  function setBusy(btn, busy, label) {
    if (!btn) return;
    if (busy) {
      btn.dataset.origLabel = btn.textContent;
      btn.disabled = true;
      btn.textContent = label;
    } else {
      btn.disabled = false;
      btn.textContent = btn.dataset.origLabel || btn.textContent;
    }
  }

  /* ------------------------------------------------------------------ *
   * Document review
   * ------------------------------------------------------------------ */
  function openReview(doc, batchId) {
    reviewModal(doc, batchId);
  }

  function discardDocument(doc, onDone) {
    confirmModal({
      title: "Discard document?",
      body:
        "This permanently deletes “" +
        (doc.title || "Untitled") +
        "” along with its classification and search index. The underlying scanned pages are not removed.",
      confirmLabel: "Discard",
      onConfirm: async () => {
        await api("/documents/" + encodeURIComponent(doc.id), { method: "DELETE" });
        toast("Document discarded.", "success");
        onDone();
      },
    });
  }

  function textViewerModal(doc) {
    modalRoot.innerHTML = "";
    modalRoot.hidden = false;

    const backdrop = el("div", { class: "modal-backdrop", onclick: close });

    const header = el("div", { class: "modal__head" }, [
      el("div", {}, [
        el("h2", { class: "modal__title" }, "Extracted text"),
        el("p", { class: "modal__sub" }, esc(doc.title || "Untitled")),
      ]),
      el(
        "button",
        { class: "modal__close", "aria-label": "Close", onclick: close },
        "✕"
      ),
    ]);

    const body = el("div", { class: "modal__body" });

    const pages = doc.page_texts || [];
    for (const page of pages) {
      if (!page) continue;
      const num = page.number != null ? page.number : 0;
      const text = (page.text || "").trim();
      const blank = !!page.blank || !text;
      const block = el("section", { class: "text-page" }, [
        el("div", { class: "text-page__head" }, "Page " + num),
      ]);
      if (blank) {
        block.appendChild(el("div", { class: "text-page__blank" }, "Blank page"));
      } else {
        block.appendChild(el("pre", { class: "text-page__text" }, text));
      }
      body.appendChild(block);
    }

    if (!pages.length) {
      body.appendChild(el("p", { class: "cell-empty" }, "No extracted text."));
    }

    const modal = el(
      "div",
      { class: "modal modal--reader", role: "dialog", "aria-modal": "true" },
      [header, body]
    );

    modalRoot.appendChild(backdrop);
    modalRoot.appendChild(modal);

    function onKey(e) {
      if (e.key === "Escape") close();
    }
    document.addEventListener("keydown", onKey);

    function close() {
      modalRoot.hidden = true;
      modalRoot.innerHTML = "";
      document.removeEventListener("keydown", onKey);
    }
  }

  function reviewModal(doc, batchId, onDone) {
    const done = onDone || (() => renderBatchDetail(batchId));
    modalRoot.innerHTML = "";
    modalRoot.hidden = false;

    const backdrop = el("div", { class: "modal-backdrop", onclick: close });

    const modal = el("div", { class: "modal", role: "dialog", "aria-modal": "true" });
    const title = el("h2", { class: "modal__title" }, "Review document");
    const sub = el("p", { class: "modal__sub" }, esc(doc.title || "Untitled"));
    const body = el("div", { class: "modal__body" });

    body.appendChild(loadingState("Loading…"));

    modal.appendChild(title);
    modal.appendChild(sub);
    modal.appendChild(body);

    modalRoot.appendChild(backdrop);
    modalRoot.appendChild(modal);

    function onKey(e) {
      if (e.key === "Escape") close();
    }
    document.addEventListener("keydown", onKey);

    function close() {
      modalRoot.hidden = true;
      modalRoot.innerHTML = "";
      document.removeEventListener("keydown", onKey);
    }

    Promise.all([getJSON("/entities"), getJSON("/categories")])
      .then(([entities, categories]) => {
        body.innerHTML = "";
        body.appendChild(buildReviewForm(doc, entities, categories, done, close));
      })
      .catch((err) => {
        body.innerHTML = "";
        body.appendChild(
          el("p", { class: "cell-muted", style: "margin:0 0 16px" }, esc(err.message))
        );
        body.appendChild(
          el("button", { class: "btn btn--ghost", onclick: () => reviewModal(doc, batchId, done) }, "Retry")
        );
      });
  }

  function buildReviewForm(doc, entities, categories, onDone, close) {
    const form = el("form", { class: "review-form" });

    // Entity (primary control)
    const entitySelect = el("select", { class: "field", name: "entity_id" });
    entitySelect.appendChild(el("option", { value: "" }, "No entity selected"));

    const people = entities.filter((e) => e.kind === "person");
    const companies = entities.filter((e) => e.kind === "company");
    const groups = [
      ["People", people],
      ["Companies", companies],
    ];
    for (const [label, list] of groups) {
      if (!list.length) continue;
      const g = el("optgroup", { label: label });
      for (const e of list) {
        g.appendChild(el("option", { value: e.id }, esc(e.name)));
      }
      entitySelect.appendChild(g);
    }

    // Pre-select the current owner when it matches a known entity by name.
    if (doc.entity) {
      const match = entities.find((e) => e.name === doc.entity);
      if (match) entitySelect.value = match.id;
    }

    // Category (filing category)
    const sortedCats = (categories || []).slice().sort((a, b) =>
      (a.path || a.name).localeCompare(b.path || b.name)
    );
    const categorySelect = el("select", { class: "field", name: "category_id" });
    categorySelect.appendChild(el("option", { value: "" }, "No category"));
    for (const c of sortedCats) {
      categorySelect.appendChild(el("option", { value: c.id }, esc(c.path || c.name)));
    }
    // Pre-select the current category if known.
    if (doc.category_id) {
      categorySelect.value = doc.category_id;
    } else if (doc.category || doc.category_path) {
      const current = doc.category_path || doc.category;
      const match = sortedCats.find((c) => c.path === current || c.name === current);
      if (match) categorySelect.value = match.id;
    }

    const docTypeInput = el("input", {
      class: "field",
      type: "text",
      name: "document_type",
      value: doc.document_type || "",
    });
    const issuerInput = el("input", {
      class: "field",
      type: "text",
      name: "issuer",
      value: doc.issuer || "",
    });
    const dateInput = el("input", {
      class: "field",
      type: "date",
      name: "date",
      value: doc.date || "",
    });

    const submitBtn = el(
      "button",
      { class: "btn btn--primary", type: "submit" },
      "Mark ready"
    );
    const cancelBtn = el("button", { class: "btn btn--ghost", type: "button", onclick: close }, "Cancel");

    const entityHint =
      entities.length === 0
        ? "No entities exist yet — add one from the Entities screen. Documents need an owner before they can be filed."
        : "Assign an owner so this document can be filed. Leave empty to keep it unassigned.";

    form.appendChild(
      el("div", { class: "field-group" }, [
        el("label", { class: "field-label", for: "f-entity" }, "Entity"),
        entitySelect,
        el("span", { class: "field-hint" }, entityHint),
      ])
    );
    entitySelect.id = "f-entity";

    form.appendChild(
      el("div", { class: "field-group" }, [
        el("label", { class: "field-label", for: "f-category" }, "Category"),
        categorySelect,
        el(
          "span",
          { class: "field-hint" },
          "Filing category. Leave “No category” to keep it unassigned."
        ),
      ])
    );
    categorySelect.id = "f-category";

    form.appendChild(
      el("div", { class: "field-group" }, [
        el("label", { class: "field-label", for: "f-type" }, "Document type"),
        docTypeInput,
      ])
    );
    docTypeInput.id = "f-type";

    form.appendChild(
      el("div", { class: "field-group" }, [
        el("label", { class: "field-label", for: "f-issuer" }, "Issuer"),
        issuerInput,
      ])
    );
    issuerInput.id = "f-issuer";

    form.appendChild(
      el("div", { class: "field-group" }, [
        el("label", { class: "field-label", for: "f-date" }, "Date"),
        dateInput,
      ])
    );
    dateInput.id = "f-date";

    form.appendChild(
      el("div", { class: "modal__actions" }, [cancelBtn, submitBtn])
    );

    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      const body = {};
      if (entitySelect.value) body.entity_id = entitySelect.value;
      if (categorySelect.value) body.category_id = categorySelect.value;
      const docType = docTypeInput.value.trim();
      const issuer = issuerInput.value.trim();
      const date = dateInput.value;
      if (docType) body.document_type = docType;
      if (issuer) body.issuer = issuer;
      if (date) body.date = date;

      submitBtn.disabled = true;
      submitBtn.textContent = "Marking ready…";
      try {
        await postJSONBody(
          "/documents/" + encodeURIComponent(doc.id) + "/review",
          body
        );
        toast("Document marked ready.", "success");
        close();
        await onDone();
      } catch (err) {
        submitBtn.disabled = false;
        submitBtn.textContent = "Mark ready";
        toast(err.message, "error");
      }
    });

    entitySelect.focus();
    return form;
  }

  /* ------------------------------------------------------------------ *
   * Entity management
   * ------------------------------------------------------------------ */  function buildAddEntityForm() {
    const form = el("form", { class: "entity-form" });

    const nameInput = el("input", {
      class: "field",
      type: "text",
      name: "name",
      placeholder: "Name (e.g. Jane Doe or Acme Corp)",
      required: true,
      autocomplete: "off",
    });

    const seg = el("div", { class: "seg", role: "radiogroup", "aria-label": "Entity kind" });
    const personRadio = el("input", { type: "radio", name: "kind", value: "person", id: "kind-person" });
    personRadio.checked = true;
    const companyRadio = el("input", { type: "radio", name: "kind", value: "company", id: "kind-company" });
    seg.appendChild(personRadio);
    seg.appendChild(el("label", { class: "seg__btn", for: "kind-person" }, "Person"));
    seg.appendChild(companyRadio);
    seg.appendChild(el("label", { class: "seg__btn", for: "kind-company" }, "Company"));

    const addBtn = el("button", { class: "btn btn--primary", type: "submit" }, "Add entity");

    form.appendChild(nameInput);
    form.appendChild(seg);
    form.appendChild(addBtn);

    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      const name = nameInput.value.trim();
      if (!name) return;
      const kind = form.querySelector('input[name="kind"]:checked').value;
      setBusy(addBtn, true, "Adding…");
      try {
        await postJSONBody("/entities", { name: name, kind: kind });
        toast("Entity added.", "success");
        await renderEntities();
      } catch (err) {
        setBusy(addBtn, false);
        toast(err.message, "error");
      }
    });

    return form;
  }

  /* ------------------------------------------------------------------ *
   * View: Sources
   * ------------------------------------------------------------------ */
  async function renderSources() {
    view.innerHTML = "";
    view.appendChild(
      el("div", { class: "page-head" }, [
        el("h1", { class: "page-head__title" }, "Sources"),
        el(
          "p",
          { class: "page-head__subtitle" },
          "Configured document sources Doko monitors for scanned pages."
        ),
      ])
    );
    view.appendChild(loadingState("Loading sources…"));

    let sources;
    try {
      sources = await getJSON("/sources");
    } catch (err) {
      view.innerHTML = "";
      view.appendChild(
        el("div", { class: "page-head" }, [el("h1", { class: "page-head__title" }, "Sources")])
      );
      view.appendChild(errorState(err));
      return;
    }

    view.innerHTML = "";
    view.appendChild(
      el("div", { class: "page-head" }, [
        el("h1", { class: "page-head__title" }, "Sources"),
        el(
          "p",
          { class: "page-head__subtitle" },
          "Configured document sources Doko monitors for scanned pages."
        ),
      ])
    );

    if (!sources.length) {
      view.appendChild(
        emptyState("No sources configured", "Add a source to begin scanning and processing documents.")
      );
      return;
    }

    const list = el("div", { class: "def-list" });
    for (const s of sources) {
      const batchMode = s.scan_batch_mode
        ? el("span", { class: "kind-tag" }, "scan batch")
        : null;
      list.appendChild(
        el("div", { class: "def-row" }, [
          el("div", {}, [
            el("div", { class: "def-row__primary" }, esc(s.name || s.id)),
            el("div", { class: "def-row__secondary" }, esc(s.path || "")),
          ]),
          el("div", { class: "def-row__badge" }, batchMode || el("span", { class: "kind-tag" }, esc(s.kind || ""))),
          el(
            "button",
            {
              class: "btn btn--ghost btn--ingest",
              type: "button",
              onclick: (e) => doIngest(s.id, e.currentTarget),
            },
            "Ingest"
          ),
          el(
            "button",
            {
              class: "btn btn--ghost btn--ingest",
              type: "button",
              onclick: () => confirmRemoveSource(s),
            },
            "Remove"
          ),
        ])
      );
    }
    view.appendChild(list);
  }

  /* ------------------------------------------------------------------ *
   * View: Entities
   * ------------------------------------------------------------------ */
  async function renderEntities() {
    view.innerHTML = "";
    view.appendChild(
      el("div", { class: "page-head" }, [
        el("h1", { class: "page-head__title" }, "Entities"),
        el(
          "p",
          { class: "page-head__subtitle" },
          "People and companies that documents are associated with. Documents need an owner before they can be filed."
        ),
      ])
    );
    view.appendChild(loadingState("Loading entities…"));

    let entities;
    try {
      entities = await getJSON("/entities");
    } catch (err) {
      view.innerHTML = "";
      view.appendChild(
        el("div", { class: "page-head" }, [el("h1", { class: "page-head__title" }, "Entities")])
      );
      view.appendChild(errorState(err));
      return;
    }

    view.innerHTML = "";
    view.appendChild(
      el("div", { class: "page-head" }, [
        el("h1", { class: "page-head__title" }, "Entities"),
        el(
          "p",
          { class: "page-head__subtitle" },
          "People and companies that documents are associated with. Documents need an owner before they can be filed."
        ),
      ])
    );

    view.appendChild(el("div", { class: "section-label" }, "Add entity"));
    view.appendChild(buildAddEntityForm());

    if (!entities.length) {
      view.appendChild(
        emptyState(
          "No entities yet",
          "Add one above. Documents can't be filed until they have an owner, so entities appear here as soon as they exist."
        )
      );
      return;
    }

    const list = el("div", { class: "def-list" });
    for (const e of entities) {
      list.appendChild(
        el("div", { class: "def-row" }, [
          el("div", { class: "def-row__primary" }, esc(e.name)),
          el("div", { class: "def-row__badge" },
            el("span", { class: "kind-tag" }, e.kind === "person" ? "Person" : "Company")
          ),
        ])
      );
    }
    view.appendChild(list);
  }

  /* ------------------------------------------------------------------ *
   * View: Categories
   * ------------------------------------------------------------------ */
  async function renderCategories() {
    view.innerHTML = "";
    view.appendChild(
      el("div", { class: "page-head" }, [
        el("h1", { class: "page-head__title" }, "Categories"),
        el(
          "p",
          { class: "page-head__subtitle" },
          "The filing category tree. Documents are filed into these folders when approved."
        ),
      ])
    );
    view.appendChild(loadingState("Loading categories…"));

    let categories;
    try {
      categories = await getJSON("/categories");
    } catch (err) {
      view.innerHTML = "";
      view.appendChild(
        el("div", { class: "page-head" }, [el("h1", { class: "page-head__title" }, "Categories")])
      );
      view.appendChild(errorState(err));
      return;
    }

    view.innerHTML = "";
    view.appendChild(
      el("div", { class: "page-head" }, [
        el("h1", { class: "page-head__title" }, "Categories"),
        el(
          "p",
          { class: "page-head__subtitle" },
          "The filing category tree. Documents are filed into these folders when approved."
        ),
      ])
    );

    view.appendChild(el("div", { class: "section-label" }, "Add category"));
    view.appendChild(buildAddCategoryForm(categories));

    if (!categories.length) {
      view.appendChild(
        emptyState(
          "No categories yet",
          "Add a category to start organizing where documents are filed."
        )
      );
      return;
    }

    view.appendChild(
      el("div", { class: "section-label" }, [
        "Categories",
        el("span", { class: "section-label__count" }, categories.length + " total"),
      ])
    );
    view.appendChild(buildCategoryTree(categories));
  }

  function buildAddCategoryForm(categories) {
    const form = el("form", { class: "entity-form" });

    const nameInput = el("input", {
      class: "field",
      type: "text",
      name: "name",
      placeholder: "Category name (e.g. Bank)",
      required: true,
      autocomplete: "off",
    });
    const parentSelect = buildParentSelect(categories, "", null);
    const addBtn = el("button", { class: "btn btn--primary", type: "submit" }, "Add category");

    form.appendChild(nameInput);
    form.appendChild(parentSelect);
    form.appendChild(addBtn);

    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      const name = nameInput.value.trim();
      if (!name) return;
      setBusy(addBtn, true, "Adding…");
      try {
        await postJSONBody("/categories", {
          name: name,
          parent_id: parentSelect.value || "",
        });
        toast("Category added.", "success");
        await renderCategories();
      } catch (err) {
        setBusy(addBtn, false);
        toast(err.message, "error");
      }
    });

    return form;
  }

  function buildParentSelect(categories, selectedId, excludeIds) {
    const select = el("select", { class: "field", name: "parent_id" });
    select.appendChild(el("option", { value: "" }, "— root —"));
    const sorted = categories
      .slice()
      .sort((a, b) => (a.path || a.name).localeCompare(b.path || b.name));
    for (const c of sorted) {
      if (excludeIds && excludeIds.has(c.id)) continue;
      const opt = el("option", { value: c.id }, esc(c.path || c.name));
      if (c.id === selectedId) opt.selected = true;
      select.appendChild(opt);
    }
    return select;
  }

  function buildCategoryTree(categories) {
    const byParent = new Map();
    for (const c of categories) {
      const key = c.parent_id || "";
      if (!byParent.has(key)) byParent.set(key, []);
      byParent.get(key).push(c);
    }
    for (const arr of byParent.values()) {
      arr.sort((a, b) => a.name.localeCompare(b.name));
    }

    const rows = [];
    function walk(parentKey, depth) {
      const children = byParent.get(parentKey) || [];
      for (const c of children) {
        rows.push({ cat: c, depth: depth });
        walk(c.id, depth + 1);
      }
    }
    walk("", 0);

    const tree = el("div", { class: "cat-tree" });
    for (const { cat, depth } of rows) {
      tree.appendChild(buildCatRow(cat, depth, categories));
    }
    return tree;
  }

  function buildCatRow(cat, depth, categories) {
    const row = el("div", {
      class: "cat-row",
      style: "padding-left:" + (16 + depth * 26) + "px",
    });
    row.appendChild(el("span", { class: "cat-row__name" }, esc(cat.name)));
    row.appendChild(el("span", { class: "cat-row__path" }, esc(cat.path || cat.name)));

    const actions = el("div", { class: "cat-row__actions" });
    actions.appendChild(
      el(
        "button",
        { class: "btn btn--ghost btn--review", type: "button", onclick: () => editCategoryModal(cat, categories) },
        "Edit"
      )
    );
    actions.appendChild(
      el(
        "button",
        { class: "btn btn--ghost btn--review", type: "button", onclick: () => requestDeleteCategory(cat, categories) },
        "Delete"
      )
    );
    row.appendChild(actions);
    return row;
  }

  function requestDeleteCategory(cat, categories) {
    const children = categories.filter((c) => c.parent_id === cat.id);
    if (children.length) {
      toast(
        "Cannot delete “" +
          cat.name +
          "” — delete " +
          (children.length === 1 ? "its child" : "its " + children.length + " children") +
          " first.",
        "error"
      );
      return;
    }
    confirmModal({
      title: "Delete category?",
      body: "Delete “" + cat.name + "”? This cannot be undone.",
      confirmLabel: "Delete",
      onConfirm: () => doDeleteCategory(cat.id),
    });
  }

  async function doDeleteCategory(id) {
    await api("/categories/" + encodeURIComponent(id), { method: "DELETE" });
    toast("Category deleted.", "success");
    await renderCategories();
  }

  function editCategoryModal(cat, categories) {
    modalRoot.innerHTML = "";
    modalRoot.hidden = false;

    const backdrop = el("div", { class: "modal-backdrop", onclick: close });

    const form = el("form", { class: "review-form" });
    const nameInput = el("input", {
      class: "field",
      type: "text",
      value: cat.name,
      autocomplete: "off",
    });
    const descendants = collectDescendants(categories, cat.id);
    const exclude = new Set([cat.id, ...descendants]);
    const parentSelect = buildParentSelect(categories, cat.parent_id || "", exclude);

    form.appendChild(
      el("div", { class: "field-group" }, [
        el("label", { class: "field-label" }, "Name"),
        nameInput,
      ])
    );
    form.appendChild(
      el("div", { class: "field-group" }, [
        el("label", { class: "field-label" }, "Parent"),
        parentSelect,
        el(
          "span",
          { class: "field-hint" },
          "Move this category under a different parent, or choose “— root —”."
        ),
      ])
    );

    const saveBtn = el("button", { class: "btn btn--primary", type: "submit" }, "Save");
    const cancelBtn = el("button", { class: "btn btn--ghost", type: "button", onclick: close }, "Cancel");
    form.appendChild(el("div", { class: "modal__actions" }, [cancelBtn, saveBtn]));

    const modal = el("div", { class: "modal", role: "dialog", "aria-modal": "true" }, [
      el("h2", { class: "modal__title" }, "Edit category"),
      el("p", { class: "modal__sub" }, esc(cat.path || cat.name)),
      el("div", { class: "modal__body" }, form),
    ]);

    modalRoot.appendChild(backdrop);
    modalRoot.appendChild(modal);

    function onKey(e) {
      if (e.key === "Escape") close();
    }
    document.addEventListener("keydown", onKey);
    function close() {
      modalRoot.hidden = true;
      modalRoot.innerHTML = "";
      document.removeEventListener("keydown", onKey);
    }

    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      const name = nameInput.value.trim();
      if (!name) return;
      saveBtn.disabled = true;
      saveBtn.textContent = "Saving…";
      try {
        await api("/categories/" + encodeURIComponent(cat.id), {
          method: "PATCH",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ name: name, parent_id: parentSelect.value || "" }),
        });
        toast("Category updated.", "success");
        close();
        await renderCategories();
      } catch (err) {
        saveBtn.disabled = false;
        saveBtn.textContent = "Save";
        toast(err.message, "error");
      }
    });

    nameInput.focus();
    nameInput.select();
  }

  function collectDescendants(categories, id) {
    const byParent = new Map();
    for (const c of categories) {
      const key = c.parent_id || "";
      if (!byParent.has(key)) byParent.set(key, []);
      byParent.get(key).push(c.id);
    }
    const result = [];
    const stack = [id];
    while (stack.length) {
      const cur = stack.pop();
      const kids = byParent.get(cur) || [];
      for (const kid of kids) {
        result.push(kid);
        stack.push(kid);
      }
    }
    return result;
  }

  /* ------------------------------------------------------------------ *
   * View: Search
   * ------------------------------------------------------------------ */
  function renderSearch() {
    view.innerHTML = "";
    view.appendChild(
      el("div", { class: "page-head" }, [
        el("h1", { class: "page-head__title" }, "Search"),
        el(
          "p",
          { class: "page-head__subtitle" },
          "Search filed documents by keyword, and narrow by document type."
        ),
      ])
    );

    const form = el("form", { class: "search-form" });
    const qInput = el("input", {
      class: "field search-form__q",
      type: "search",
      name: "q",
      placeholder: "Search your documents…",
      autocomplete: "off",
      autofocus: true,
      required: true,
    });
    const typeInput = el("input", {
      class: "field search-form__type",
      type: "text",
      name: "type",
      placeholder: "Type (optional)",
      autocomplete: "off",
    });

    const modeSeg = el("div", {
      class: "seg",
      role: "radiogroup",
      "aria-label": "Search mode",
    });
    const modes = [
      ["keyword", "Keyword"],
      ["semantic", "Semantic"],
      ["hybrid", "Hybrid"],
    ];
    for (const [value, label] of modes) {
      const radio = el("input", {
        type: "radio",
        name: "mode",
        value: value,
        id: "mode-" + value,
      });
      if (value === "hybrid") radio.checked = true;
      modeSeg.appendChild(radio);
      modeSeg.appendChild(
        el("label", { class: "seg__btn", for: "mode-" + value }, label)
      );
    }

    const submitBtn = el("button", { class: "btn btn--primary", type: "submit" }, "Search");
    form.appendChild(qInput);
    form.appendChild(modeSeg);
    form.appendChild(typeInput);
    form.appendChild(submitBtn);

    const resultsRegion = el("div", { class: "search-results-region" });

    view.appendChild(form);
    view.appendChild(
      el(
        "p",
        { class: "search-form__caption" },
        "Keyword matches exact words · Semantic finds by meaning · Hybrid combines both."
      )
    );
    view.appendChild(resultsRegion);

    resultsRegion.appendChild(
      emptyState(
        "Search your documents",
        "Enter a keyword to search titles, document types, owners, and full text."
      )
    );

    form.addEventListener("submit", (e) => {
      e.preventDefault();
      const q = qInput.value.trim();
      if (!q) return;
      const type = typeInput.value.trim();
      const mode = form.querySelector('input[name="mode"]:checked').value;
      performSearch(q, type, mode, resultsRegion, submitBtn);
    });
  }

  async function performSearch(q, type, mode, resultsRegion, btn) {
    setBusy(btn, true, "Searching…");
    resultsRegion.innerHTML = "";
    resultsRegion.appendChild(loadingState("Searching…"));

    let results;
    try {
      const params = new URLSearchParams({ q: q });
      if (type) params.set("type", type);
      if (mode && mode !== "keyword") params.set("mode", mode);
      results = await getJSON("/search?" + params.toString());
    } catch (err) {
      setBusy(btn, false);
      resultsRegion.innerHTML = "";
      resultsRegion.appendChild(errorState(err));
      return;
    }
    setBusy(btn, false);

    resultsRegion.innerHTML = "";
    if (!results.length) {
      resultsRegion.appendChild(
        emptyState(
          "No results",
          "No documents matched your query. Try a different keyword or type."
        )
      );
      return;
    }

    resultsRegion.appendChild(
      el("div", { class: "section-label" }, [
        "Results",
        el("span", { class: "section-label__count" }, results.length + " found"),
      ])
    );

    const list = el("ul", { class: "search-results" });
    for (const r of results) list.appendChild(buildResultRow(r));
    resultsRegion.appendChild(list);
  }

  function buildResultRow(r) {
    const row = el("li", { class: "search-result" });

    // Whole row click-through to the document detail view.
    if (r.document_id) {
      row.classList.add("search-result--clickable");
      row.setAttribute("role", "link");
      row.setAttribute("tabindex", "0");
      const open = () =>
        (location.hash = "#/documents/" + encodeURIComponent(r.document_id));
      row.addEventListener("click", open);
      row.addEventListener("keydown", (e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          open();
        }
      });
    }

    const head = el("div", { class: "search-result__head" });
    head.appendChild(el("span", { class: "search-result__title" }, esc(r.title || "Untitled")));
    if (r.document_type) {
      head.appendChild(el("span", { class: "search-result__type" }, esc(r.document_type)));
    }
    if (r.kind === "summary") {
      head.appendChild(el("span", { class: "tag-summary" }, "summary"));
    }
    if (r.filed_path) {
      const fileState = fileStatePill(r.file_state);
      if (fileState) head.appendChild(fileState);
      head.appendChild(
        el(
          "a",
          {
            class: "search-result__file",
            href: "/api/documents/" + encodeURIComponent(r.document_id) + "/file",
            target: "_blank",
            rel: "noopener",
            onclick: (e) => e.stopPropagation(),
          },
          "Open file"
        )
      );
    }
    row.appendChild(head);

    const meta = el("div", { class: "search-result__meta" });
    const metaParts = [];
    if (r.entity) metaParts.push([esc(r.entity), "cell-mono"]);
    if (r.document_id) metaParts.push([esc(r.document_id), "cell-muted"]);
    if (metaParts.length) {
      metaParts.forEach(([text, cls], i) => {
        if (i > 0) meta.appendChild(document.createTextNode(" · "));
        meta.appendChild(el("span", { class: cls }, text));
      });
      row.appendChild(meta);
    }

    if (r.snippet) {
      row.appendChild(renderSnippet(r.snippet));
    }

    return row;
  }

  // Render a server snippet containing `<mark>…</mark>` highlights safely:
  // split on the exact mark tags, escape nothing into innerHTML — everything
  // is emitted as text nodes except the highlighted spans.
  function renderSnippet(snippet) {
    const parts = String(snippet || "").split(/<\/?mark>/);
    const wrap = el("div", { class: "search-result__snippet" });
    parts.forEach((part, i) => {
      if (!part) return;
      if (i % 2 === 1) {
        wrap.appendChild(el("mark", {}, part));
      } else {
        wrap.appendChild(document.createTextNode(part));
      }
    });
    return wrap;
  }

  /* ------------------------------------------------------------------ *
   * View: Document detail
   * ------------------------------------------------------------------ */
  async function renderDocumentDetail(id) {
    view.innerHTML = "";
    view.appendChild(loadingState("Loading document…"));

    let doc;
    try {
      doc = await getJSON("/documents/" + encodeURIComponent(id));
    } catch (err) {
      view.innerHTML = "";
      view.appendChild(
        el("div", {}, [
          el(
            "button",
            { class: "btn btn--back", onclick: () => goBack() },
            "← Back"
          ),
        ])
      );
      view.appendChild(errorState(err));
      return;
    }

    view.innerHTML = "";

    const meta = DOC_STATUS[doc.status] || { label: doc.status, tone: "neutral" };

    // Head
    view.appendChild(
      el("div", { class: "detail-head" }, [
        el("div", {}, [
          el(
            "button",
            { class: "btn btn--back", onclick: () => goBack() },
            "← Back"
          ),
          el(
            "h1",
            { class: "detail-head__title", style: "margin-top:14px" },
            esc(doc.title || "Untitled")
          ),
          el("div", { class: "detail-head__meta" }, [
            el("span", { class: "meta-id" }, esc(doc.id)),
            el("span", { class: "meta-sep" }, "·"),
            el("span", {}, "Batch " + esc(doc.batch_id || "—")),
          ]),
        ]),
        statusPill(meta, doc.status),
      ])
    );

    // Description (AI summary) — prominent.
    if (doc.description) {
      view.appendChild(
        el("section", { class: "detail-summary", "aria-label": "Summary" }, [
          el("div", { class: "detail-summary__label" }, "Summary"),
          el("p", { class: "detail-summary__text" }, esc(doc.description)),
        ])
      );
    }

    // Details grid.
    const fields = [
      ["Document type", doc.document_type, true],
      ["Issuer", doc.issuer, false],
      ["Date", doc.date, true],
      ["Entity", doc.entity, true],
      ["Language", doc.language, false],
      ["Tax year", doc.tax_year && doc.tax_year !== 0 ? String(doc.tax_year) : "", false],
      ["Covered period", doc.covered_period, false],
      ["Pages", doc.pages != null ? String(doc.pages) : "", true],
    ];

    view.appendChild(
      el("section", { class: "detail-panel" }, [
        el("div", { class: "section-label" }, "Details"),
        el(
          "div",
          { class: "detail-fields" },
          fields.map(([label, value, isMono]) => detailField(label, value, isMono))
        ),
      ])
    );

    // Extra (ad-hoc, schema-less) metadata captured during classification.
    const extra = doc.extra;
    if (extra && typeof extra === "object" && Object.keys(extra).length) {
      const extraFields = Object.entries(extra).map(([key, value]) => [
        key,
        formatExtraValue(value),
        true,
      ]);
      view.appendChild(
        el("section", { class: "detail-panel" }, [
          el("div", { class: "section-label" }, "Extra metadata"),
          el(
            "div",
            { class: "detail-fields detail-fields--extra" },
            extraFields.map(([label, value, isMono]) =>
              detailField(label, value, isMono)
            )
          ),
        ])
      );
    }

    // Extracted (OCR) text — opened in a scrollable viewer to avoid clutter.
    const pageTexts = doc.page_texts || [];
    const hasText = pageTexts.some((p) => p && p.text && p.text.trim());
    view.appendChild(
      el("section", { class: "detail-panel" }, [
        el("div", { class: "section-label" }, "Extracted text"),
        el(
          "div",
          { class: "detail-text-actions" },
          hasText
            ? el(
                "button",
                {
                  class: "btn btn--ghost",
                  type: "button",
                  onclick: () => textViewerModal(doc),
                },
                "View extracted text"
              )
            : el("span", { class: "cell-empty" }, "No extracted text.")
        ),
      ])
    );

    // References.
    const refs = doc.references || [];
    view.appendChild(
      el("div", { class: "section-label" }, [
        "References",
        el("span", { class: "section-label__count" }, refs.length + " total"),
      ])
    );
    if (!refs.length) {
      view.appendChild(
        el("p", { class: "cell-empty", style: "margin:0" }, "No references recorded.")
      );
    } else {
      const refList = el("ul", { class: "ref-list" });
      for (const ref of refs) {
        refList.appendChild(el("li", { class: "ref-list__item" }, esc(ref)));
      }
      view.appendChild(refList);
    }

    // Edit (assign/change owner or adjust details) — available until filed.
    if (doc.status !== "filed") {
      view.appendChild(
        el("div", { class: "action-bar" }, [
          el("span", { class: "action-bar__hint" }, "Assign an owner or adjust document details."),
          el(
            "button",
            {
              class: "btn btn--ghost",
              type: "button",
              onclick: () =>
                reviewModal(doc, doc.batch_id, () => renderDocumentDetail(doc.id)),
            },
            "Edit"
          ),
          el(
            "button",
            {
              class: "btn btn--danger",
              type: "button",
              onclick: () =>
                discardDocument(doc, () => {
                  location.hash = "#/batches/" + encodeURIComponent(doc.batch_id);
                }),
            },
            "Discard document"
          ),
        ])
      );
    }

    // Filed file. The link goes through the storage reference, so it keeps
    // working after renames at the destination; the state pill warns when
    // the last observation was degraded.
    if (doc.filed_path) {
      const statePill = fileStatePill(doc.file_state);
      view.appendChild(
        el("div", { class: "action-bar" }, [
          el("span", { class: "action-bar__hint" }, [
            "Filed at ",
            el("span", { class: "cell-mono" }, esc(doc.filed_path)),
          ]),
          statePill,
          el(
            "a",
            {
              class: "btn btn--primary",
              href: "/api/documents/" + encodeURIComponent(doc.id) + "/file",
              target: "_blank",
              rel: "noopener",
            },
            "Open file"
          ),
        ])
      );
    }
  }

  function formatExtraValue(value) {
    if (value == null) return "";
    if (typeof value === "object") return JSON.stringify(value);
    return String(value);
  }

  function detailField(label, value, isMono) {
    const valueNode = value
      ? el("span", { class: isMono ? "cell-mono" : "" }, esc(value))
      : el("span", { class: "cell-empty" }, "—");
    return el("div", { class: "detail-field" }, [
      el("div", { class: "detail-field__label" }, label),
      el("div", { class: "detail-field__value" }, valueNode),
    ]);
  }

  function goBack() {
    if (window.history.length > 1) history.back();
    else location.hash = "#/batches";
  }

  /* ------------------------------------------------------------------ *
   * Data caching
   * ------------------------------------------------------------------ */
  async function ensureSources() {
    if (state.sourcesById.size) return;
    try {
      const sources = await getJSON("/sources");
      for (const s of sources) state.sourcesById.set(s.id, s.name);
    } catch (_) {
      /* non-fatal */
    }
  }

  /* ------------------------------------------------------------------ *
   * Router
   * ------------------------------------------------------------------ */
  const routes = [
    { match: /^#\/documents\/([^/]+)$/, handler: (m) => renderDocumentDetail(decodeURIComponent(m[1])) },
    { match: /^#\/batches\/([^/]+)$/, handler: (m) => renderBatchDetail(decodeURIComponent(m[1])) },
    { match: /^#\/sources$/, handler: () => renderSources() },
    { match: /^#\/entities$/, handler: () => renderEntities() },
    { match: /^#\/categories$/, handler: () => renderCategories() },
    { match: /^#\/search$/, handler: () => renderSearch() },
    { match: /^#\/batches$/, handler: () => renderBatches() },
    { match: /^#\/?$/, handler: () => renderBatches() },
  ];

  function currentSection(hash) {
    if (/^#\/documents\//.test(hash)) return "documents";
    if (/^#\/batches\//.test(hash) || /^#\/batches$/.test(hash) || /^#\/?$/.test(hash))
      return "batches";
    if (/^#\/sources/.test(hash)) return "sources";
    if (/^#\/entities/.test(hash)) return "entities";
    if (/^#\/categories/.test(hash)) return "categories";
    if (/^#\/search/.test(hash)) return "search";
    return "batches";
  }

  function route() {
    const hash = location.hash || "#/batches";
    for (const r of routes) {
      const m = hash.match(r.match);
      if (m) {
        r.handler(m);
        break;
      }
    }
    updateNav(hash);
    if (view) view.scrollTop = 0;
    window.scrollTo(0, 0);
  }

  function updateNav(hash) {
    const section = currentSection(hash);
    document.querySelectorAll(".nav a").forEach((a) => {
      if (a.dataset.nav === section) a.setAttribute("aria-current", "page");
      else a.removeAttribute("aria-current");
    });
  }

  window.addEventListener("hashchange", route);
  route();
})();
