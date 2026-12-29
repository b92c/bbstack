(() => {
  const RELEASE_BASE = "https://github.com/b92c/bbstack/releases/download/v0.2.0";

  // 1. OS / Architecture detection for primary Hero download CTA
  const heroBtn = document.getElementById("heroDownloadBtn");
  const heroLabel = document.getElementById("heroDownloadLabel");
  const heroNote = document.getElementById("heroPlatformNote");

  async function detectDownloadTarget() {
    if (!heroBtn || !heroLabel) return;
    const ua = navigator.userAgent.toLowerCase();
    let os = "darwin";
    let arch = "arm64";
    let display = "macOS (Apple Silicon)";

    const isLinux = ua.includes("linux") && !ua.includes("android");
    const isWin = ua.includes("win");

    if (isLinux) {
      os = "linux";
      arch = ua.includes("aarch64") || ua.includes("arm64") ? "arm64" : "amd64";
      display = arch === "arm64" ? "Linux (ARM64)" : "Linux (x86_64)";
    } else if (isWin) {
      heroBtn.href = "https://github.com/b92c/bbstack/releases/tag/v0.2.0";
      heroLabel.textContent = "Download v0.2.0";
      if (heroNote) {
        heroNote.innerHTML = 'Prebuilt binaries for macOS &amp; Linux (<code>arm64</code> / <code>amd64</code>) — <a href="#download">see all builds &amp; Go install</a>';
      }
      return;
    } else if (navigator.userAgentData?.getHighEntropyValues) {
      try {
        const hints = await navigator.userAgentData.getHighEntropyValues(["architecture", "platform"]);
        if (hints.platform?.toLowerCase().includes("mac")) {
          os = "darwin";
          arch = hints.architecture === "x86" ? "amd64" : "arm64";
          display = arch === "arm64" ? "macOS (Apple Silicon)" : "macOS (Intel)";
        } else if (hints.platform?.toLowerCase().includes("linux")) {
          os = "linux";
          arch = hints.architecture === "arm" ? "arm64" : "amd64";
          display = arch === "arm64" ? "Linux (ARM64)" : "Linux (x86_64)";
        }
      } catch {
        // Keep safe default (darwin_arm64)
      }
    }

    heroBtn.href = `${RELEASE_BASE}/bbstack_0.2.0_${os}_${arch}.tar.gz`;
    heroLabel.textContent = `Download for ${display}`;
  }
  detectDownloadTarget();

  // 2. Accessible tabs with keyboard Left/Right navigation
  const tabs = Array.from(document.querySelectorAll('[role="tab"]'));
  const panels = Array.from(document.querySelectorAll('[role="tabpanel"]'));

  function activateTab(tab, moveFocus = false) {
    const targetId = tab.getAttribute("aria-controls");
    tabs.forEach((t) => {
      const selected = t === tab;
      t.setAttribute("aria-selected", String(selected));
      t.tabIndex = selected ? 0 : -1;
    });
    panels.forEach((p) => {
      p.hidden = p.id !== targetId;
    });
    if (moveFocus) tab.focus();
  }

  tabs.forEach((tab, index) => {
    tab.addEventListener("click", () => activateTab(tab));
    tab.addEventListener("keydown", (event) => {
      if (event.key === "ArrowRight") {
        event.preventDefault();
        activateTab(tabs[(index + 1) % tabs.length], true);
      } else if (event.key === "ArrowLeft") {
        event.preventDefault();
        activateTab(tabs[(index - 1 + tabs.length) % tabs.length], true);
      } else if (event.key === "Home") {
        event.preventDefault();
        activateTab(tabs[0], true);
      } else if (event.key === "End") {
        event.preventDefault();
        activateTab(tabs[tabs.length - 1], true);
      }
    });
  });

  // 3. One-click copy buttons
  document.querySelectorAll(".copy-btn").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const targetId = btn.dataset.copyTarget;
      const text = targetId
        ? document.getElementById(targetId)?.textContent ?? ""
        : btn.dataset.copy ?? "";
      if (!text) return;

      try {
        await navigator.clipboard.writeText(text.trim());
        const original = btn.textContent;
        btn.textContent = "Copied!";
        btn.classList.add("copied");
        setTimeout(() => {
          btn.textContent = original;
          btn.classList.remove("copied");
        }, 1600);
      } catch {
        btn.textContent = "Failed";
        setTimeout(() => {
          btn.textContent = "Copy";
        }, 1600);
      }
    });
  });

  // 4. Native <dialog> lightbox with closedby="any" + Safari fallback
  const dialog = document.getElementById("lightbox");
  const lightboxImg = document.getElementById("lightboxImg");
  const lightboxTitle = document.getElementById("lightboxTitle");

  if (dialog && lightboxImg && lightboxTitle) {
    document.querySelectorAll(".gallery-card").forEach((card) => {
      card.addEventListener("click", () => {
        const src = card.dataset.lightbox;
        const caption = card.dataset.caption || "Screenshot";
        if (!src) return;
        lightboxImg.src = src;
        lightboxImg.alt = caption;
        lightboxTitle.textContent = caption;
        dialog.showModal();
      });
    });

    // Mandatory fallback for browsers without <dialog closedby> support (e.g. Safari)
    if (!("closedBy" in HTMLDialogElement.prototype)) {
      dialog.addEventListener("click", (event) => {
        if (event.target !== dialog) return;
        const rect = dialog.getBoundingClientRect();
        const isDialogContent = (
          rect.top <= event.clientY &&
          event.clientY <= rect.top + rect.height &&
          rect.left <= event.clientX &&
          event.clientX <= rect.left + rect.width
        );
        if (isDialogContent) return;
        dialog.close();
      });
    }
  }
})();
