(() => {
  "use strict";
  const statusEl = document.getElementById("status");
  const devicesEl = document.getElementById("devices");
  const codeArea = document.getElementById("code-area");
  const codeEl = document.getElementById("enroll-code");
  let csrf = "";

  function readCookie(name) {
    const item = document.cookie.split("; ").find(v => v.startsWith(name + "="));
    return item ? decodeURIComponent(item.slice(name.length + 1)) : "";
  }
  csrf = readCookie("tdm_csrf");

  async function api(url, options = {}) {
    const headers = new Headers(options.headers || {});
    headers.set("X-CSRF-Token", csrf);
    if (options.body) headers.set("Content-Type", "application/json");
    const response = await fetch(url, {...options, headers, credentials:"same-origin"});
    if (response.status === 401) location.href = "/login";
    if (!response.ok) throw new Error((await response.text()) || `HTTP ${response.status}`);
    return response.status === 204 ? null : response.json();
  }
  function render(devices) {
    devicesEl.replaceChildren();
    if (!devices.length) {
      const p = document.createElement("p"); p.className = "muted"; p.textContent = "登録端末はありません。"; devicesEl.append(p); return;
    }
    for (const d of devices) {
      const card = document.createElement("article"); card.className = "device";
      const info = document.createElement("div");
      const h = document.createElement("h3"); h.textContent = d.name;
      const meta = document.createElement("p"); meta.className = "muted";
      meta.textContent = `ID: ${d.id} ・ Version: ${d.app_version || "不明"} ・ 最終応答: ${new Date(d.last_seen).toLocaleString()}`;
      const badge = document.createElement("span"); badge.className = "pill" + (d.online ? "" : " off"); badge.textContent = d.online ? "オンライン" : "オフライン";
      info.append(h,meta,badge);
      const remove = document.createElement("button"); remove.className = "danger"; remove.textContent = "登録解除";
      remove.addEventListener("click", async () => {
        if (!confirm("この端末の登録を解除しますか？端末からの次回応答は拒否されます。")) return;
        try { await api("/api/devices/" + encodeURIComponent(d.id), {method:"DELETE"}); await refresh(); }
        catch(e) { alert("解除に失敗しました: " + e.message); }
      });
      card.append(info,remove); devicesEl.append(card);
    }
    statusEl.textContent = `${devices.length} 台を表示中`;
  }
  async function refresh() {
    try { const data = await api("/api/devices"); render(data.devices || []); }
    catch(e) { statusEl.textContent = "取得エラー: " + e.message; }
  }
  document.getElementById("new-code").addEventListener("click", async () => {
    try {
      const data = await api("/api/enrollments", {method:"POST", body:"{}"});
      codeEl.textContent = data.code; codeArea.hidden = false;
    } catch(e) { alert("登録コード発行に失敗: " + e.message); }
  });
  document.getElementById("copy-code").addEventListener("click", async () => {
    try { await navigator.clipboard.writeText(codeEl.textContent); alert("コピーしました"); }
    catch(_) { alert("コピーできませんでした。コードを選択してコピーしてください。"); }
  });
  function connect() {
    const scheme = location.protocol === "https:" ? "wss:" : "ws:";
    const ws = new WebSocket(`${scheme}//${location.host}/api/ws`);
    ws.onmessage = e => { try { render(JSON.parse(e.data).devices || []); } catch(_) {} };
    ws.onclose = () => setTimeout(connect, 3000);
    ws.onerror = () => ws.close();
  }
  refresh(); connect(); setInterval(refresh, 60000);
})();
