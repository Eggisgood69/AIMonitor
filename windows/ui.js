// 注入到 WebView2 每個頁面（只在 claude.ai 上作用）
// 1. window.__aimonPoll()：用登入狀態查 Claude 用量，回傳給程式
// 2. 在 /api/organizations 這個輕量頁面上畫出狀態頁
(function () {
  if (location.hostname !== "claude.ai") return;
  // 放進 innerHTML 的外來字串（螢幕回報的型號 / 版本 / ID、埠名稱）一律跳脫：只會成為文字或屬性值
  const H = (t) => String(t ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);

  window.__aimonPoll = async function () {
    try {
      const r = await fetch("/api/organizations", { credentials: "include", cache: "no-store" });
      // 401 / 403 = 沒登入；其他（429、5xx）是 claude.ai 暫時出錯，不知道有沒有登入：只回報狀態碼（以前也當成沒登入，畫面會叫人重新登入）
      if (!r.ok) { await window.aimonUsage(JSON.stringify(r.status === 401 || r.status === 403 ? { login: false, status: r.status } : { status: r.status })); return; }
      let orgs = await r.json();
      if (!Array.isArray(orgs) || !orgs.length) { await window.aimonUsage(JSON.stringify({ login: false, status: 0 })); return; }
      // 有聊天功能的組織優先；逐一嘗試，直到拿到用量
      orgs = orgs.slice().sort((a, b) => ((b.capabilities || []).includes("chat") ? 1 : 0) - ((a.capabilities || []).includes("chat") ? 1 : 0));
      const tried = [];
      for (const o of orgs) {
        if (!o || !o.uuid) continue;
        const u = await fetch("/api/organizations/" + o.uuid + "/usage", { credentials: "include", cache: "no-store" });
        const text = await u.text();
        let usage = null;
        try { usage = JSON.parse(text); } catch (_) {}
        if (u.ok && usage && (usage.five_hour || usage.seven_day)) {
          window.__aimonOrg = o.uuid;   // 對話列表也用讀到額度的這個組織（多組織帳號取錯會拿到空列表）
          await window.aimonUsage(JSON.stringify({ login: true, status: u.status, usage, now: u.headers.get("date") || "" }));
          return;
        }
        tried.push({ org: (o.name || "").slice(0, 40), caps: o.capabilities || [], status: u.status, body: text.slice(0, 300) });
      }
      await window.aimonUsage(JSON.stringify({ login: true, status: -1, usage: null, diag: tried }));
    } catch (e) {
      try { await window.aimonUsage(JSON.stringify({ error: String(e) })); } catch (_) {}
    }
  };
  setTimeout(() => window.__aimonPoll(), 1500);

  // Claude App 的聊天在跑時，程式每 2 秒叫一次（claudechat*.go）：讀 claude.ai 的對話列表（網頁自己用的同一個），
  // 只挑標題與幾個時間送回去，不讀對話內容。欄位不見就回報失敗，程式就不用這份資料
  window.__aimonConv = async function () {
    const send = (o) => { try { window.aimonConv(JSON.stringify(o)); } catch (_) {} };
    try {
      const org = window.__aimonOrg;
      if (!org) { send({ ok: false, status: -4 }); return; }
      const r = await fetch("/api/organizations/" + org + "/chat_conversations_v2?limit=30&offset=0&archived=false&consistency=eventual",
        { credentials: "include", cache: "no-store" });
      if (!r.ok) { send({ ok: false, status: r.status }); return; }
      const j = await r.json();
      const arr = j && Array.isArray(j.data) ? j.data : null;
      // 欄位不見 = 網頁改版了，不用這份資料。last_settled_at 有沒有（hs）交給程式判斷（claudechat.go schemaOKLocked）：
      // 還沒寫完的新對話本來就沒有它，要知道哪些對話剛才就在寫才分得出來
      if (!arr || !arr.every((c) => c && "updated_at" in c)) { send({ ok: false, status: -3 }); return; }
      const date = r.headers.get("date") || "";
      send({ ok: true, status: r.status, now: date,
        convs: arr.map((c) => ({ id: String(c.uuid || ""), name: String(c.name || ""), upd: String(c.updated_at || ""), set: String(c.last_settled_at || ""), hs: "last_settled_at" in c, cre: String(c.created_at || "") })) });
    } catch (e) {
      send({ ok: false, status: -1 });
    }
  };

  if (location.pathname !== "/api/organizations") return;

  // ---------------- 狀態頁 ----------------
  const NAMES = { claude: "Claude", chatgpt: "ChatGPT", gemini: "Gemini", none: "—" };
  // 原廠圖示（路徑取自 Simple Icons，CC0；內嵌 SVG，不從外部載入）
  const LOGOS = {
    claude: `<svg viewBox="0 0 24 24"><path fill="#D97757" d="m4.7144 15.9555 4.7174-2.6471.079-.2307-.079-.1275h-.2307l-.7893-.0486-2.6956-.0729-2.3375-.0971-2.2646-.1214-.5707-.1215-.5343-.7042.0546-.3522.4797-.3218.686.0608 1.5179.1032 2.2767.1578 1.6514.0972 2.4468.255h.3886l.0546-.1579-.1336-.0971-.1032-.0972L6.973 9.8356l-2.55-1.6879-1.3356-.9714-.7225-.4918-.3643-.4614-.1578-1.0078.6557-.7225.8803.0607.2246.0607.8925.686 1.9064 1.4754 2.4893 1.8336.3643.3035.1457-.1032.0182-.0728-.164-.2733-1.3539-2.4467-1.445-2.4893-.6435-1.032-.17-.6194c-.0607-.255-.1032-.4674-.1032-.7285L6.287.1335 6.6997 0l.9957.1336.419.3642.6192 1.4147 1.0018 2.2282 1.5543 3.0296.4553.8985.2429.8318.091.255h.1579v-.1457l.1275-1.706.2368-2.0947.2307-2.6957.0789-.7589.3764-.9107.7468-.4918.5828.2793.4797.686-.0668.4433-.2853 1.8517-.5586 2.9021-.3643 1.9429h.2125l.2429-.2429.9835-1.3053 1.6514-2.0643.7286-.8196.85-.9046.5464-.4311h1.0321l.759 1.1293-.34 1.1657-1.0625 1.3478-.8804 1.1414-1.2628 1.7-.7893 1.36.0729.1093.1882-.0183 2.8535-.607 1.5421-.2794 1.8396-.3157.8318.3886.091.3946-.3278.8075-1.967.4857-2.3072.4614-3.4364.8136-.0425.0304.0486.0607 1.5482.1457.6618.0364h1.621l3.0175.2247.7892.522.4736.6376-.079.4857-1.2142.6193-1.6393-.3886-3.825-.9107-1.3113-.3279h-.1822v.1093l1.0929 1.0686 2.0035 1.8092 2.5075 2.3314.1275.5768-.3218.4554-.34-.0486-2.2039-1.6575-.85-.7468-1.9246-1.621h-.1275v.17l.4432.6496 2.3436 3.5214.1214 1.0807-.17.3521-.6071.2125-.6679-.1214-1.3721-1.9246L14.38 17.959l-1.1414-1.9428-.1397.079-.674 7.2552-.3156.3703-.7286.2793-.6071-.4614-.3218-.7468.3218-1.4753.3886-1.9246.3157-1.53.2853-1.9004.17-.6314-.0121-.0425-.1397.0182-1.4328 1.9672-2.1796 2.9446-1.7243 1.8456-.4128.164-.7164-.3704.0667-.6618.4008-.5889 2.386-3.0357 1.4389-1.882.929-1.0868-.0062-.1579h-.0546l-6.3385 4.1164-1.1293.1457-.4857-.4554.0608-.7467.2307-.2429 1.9064-1.3114Z"/></svg>`,
    chatgpt: `<svg viewBox="0 0 24 24"><path fill="#FFFFFF" d="M22.2819 9.8211a5.9847 5.9847 0 0 0-.5157-4.9108 6.0462 6.0462 0 0 0-6.5098-2.9A6.0651 6.0651 0 0 0 4.9807 4.1818a5.9847 5.9847 0 0 0-3.9977 2.9 6.0462 6.0462 0 0 0 .7427 7.0966 5.98 5.98 0 0 0 .511 4.9107 6.051 6.051 0 0 0 6.5146 2.9001A5.9847 5.9847 0 0 0 13.2599 24a6.0557 6.0557 0 0 0 5.7718-4.2058 5.9894 5.9894 0 0 0 3.9977-2.9001 6.0557 6.0557 0 0 0-.7475-7.0729zm-9.022 12.6081a4.4755 4.4755 0 0 1-2.8764-1.0408l.1419-.0804 4.7783-2.7582a.7948.7948 0 0 0 .3927-.6813v-6.7369l2.02 1.1686a.071.071 0 0 1 .038.052v5.5826a4.504 4.504 0 0 1-4.4945 4.4944zm-9.6607-4.1254a4.4708 4.4708 0 0 1-.5346-3.0137l.142.0852 4.783 2.7582a.7712.7712 0 0 0 .7806 0l5.8428-3.3685v2.3324a.0804.0804 0 0 1-.0332.0615L9.74 19.9502a4.4992 4.4992 0 0 1-6.1408-1.6464zM2.3408 7.8956a4.485 4.485 0 0 1 2.3655-1.9728V11.6a.7664.7664 0 0 0 .3879.6765l5.8144 3.3543-2.0201 1.1685a.0757.0757 0 0 1-.071 0l-4.8303-2.7865A4.504 4.504 0 0 1 2.3408 7.872zm16.5963 3.8558L13.1038 8.364 15.1192 7.2a.0757.0757 0 0 1 .071 0l4.8303 2.7913a4.4944 4.4944 0 0 1-.6765 8.1042v-5.6772a.79.79 0 0 0-.407-.667zm2.0107-3.0231l-.142-.0852-4.7735-2.7818a.7759.7759 0 0 0-.7854 0L9.409 9.2297V6.8974a.0662.0662 0 0 1 .0284-.0615l4.8303-2.7866a4.4992 4.4992 0 0 1 6.6802 4.66zM8.3065 12.863l-2.02-1.1638a.0804.0804 0 0 1-.038-.0567V6.0742a4.4992 4.4992 0 0 1 7.3757-3.4537l-.142.0805L8.704 5.459a.7948.7948 0 0 0-.3927.6813zm1.0976-2.3654l2.602-1.4998 2.6069 1.4998v2.9994l-2.5974 1.4997-2.6067-1.4997Z"/></svg>`,
    gemini: `<svg viewBox="0 0 24 24"><defs><linearGradient id="gmg" x1="0" y1="1" x2="1" y2="0"><stop offset="0" stop-color="#4796E3"/><stop offset=".5" stop-color="#9177C7"/><stop offset="1" stop-color="#CA6673"/></linearGradient></defs><path fill="url(#gmg)" d="M11.04 19.32Q12 21.51 12 24q0-2.49.93-4.68.96-2.19 2.58-3.81t3.81-2.55Q21.51 12 24 12q-2.49 0-4.68-.93a12.3 12.3 0 0 1-3.81-2.58 12.3 12.3 0 0 1-2.58-3.81Q12 2.49 12 0q0 2.49-.96 4.68-.93 2.19-2.55 3.81a12.3 12.3 0 0 1-3.81 2.58Q2.49 12 0 12q2.49 0 4.68.96 2.19.93 3.81 2.55t2.55 3.81"/></svg>`,
  };
  LOGOS.chatgpt = LOGOS.chatgpt.replace('fill="#FFFFFF"', 'style="fill:var(--gpt)"');   // 淺色主題時白色看不到，跟著主題換色
  // 同一頁放好幾個 Gemini 圖示時，漸層的 id 要各自不同：url(#gmg) 會指到第一個，它在隱藏的分頁裡就整個畫不出來
  let logoN = 0;
  const logo = (ai) => { const id = "gmg" + ++logoN; return (LOGOS[ai] || "").replace(/gmg/g, id); };
  const ST = { idle: "待命", done: "完成", working: "生成中", review: "需審核", error: "錯誤" };
  const COL = { idle: "var(--mut)", done: "var(--grn)", working: "var(--grn)", review: "var(--yel)", error: "var(--red)" };
  const SRC = { app: "桌面 App", web: "瀏覽器", ext: "網頁", cc: "Agent", cx: "Codex", or: "Orca" };   // Claude Code 分不出是 App 的 Code 分頁還是終端機

  function build() {
    document.documentElement.innerHTML = `
<head><meta charset="utf-8"><title>AI 狀態指示燈</title>
<style>
  /* 極簡、平面：沒有卡片外框、陰影、漸層、膠囊按鈕，也不用「·」「●」當裝飾；分區只靠細線與留白（1.19.5）。
     淺色 / 深色兩套顏色都是變數（右上角或設定分頁切換，記在 localStorage），不要寫死色碼 */
  :root, html[data-theme=dark] {
    color-scheme:dark; --bg:#121212; --fg:#f4f4f4; --mut:#999; --line:#262626; --line2:#3c3c3c; --track:#2c2c2c; --gpt:#e5e5ea;
    --link:#f4f4f4; --blue:#f4f4f4; --yel:#ffd60a; --red:#ff6961; --grn:#30d158; --pop:#1e1e1e; --btn:#1c1c1c; --hov:#282828; --sel:#2e2e2e;
    --act:#f4f4f4; --actfg:#121212; --focus:#f4f4f4; --grid:#2c2c2c; --grid2:#1c1c1c; --card:#121212; --rc:6px; --rb:0px; --ra:10px; --rw:0px; }
  html[data-theme=light] {
    color-scheme:light; --bg:#fff; --fg:#161616; --mut:#666; --line:#e9e9e9; --line2:#cdcdcd; --track:#e6e6e6; --gpt:#161616; --link:#161616;
    --blue:#161616; --yel:#8a6100; --red:#c8261c; --grn:#1a7f37; --pop:#fff; --btn:#fff; --hov:#f3f3f3; --sel:#ebebeb; --act:#161616;
    --actfg:#fff; --focus:#161616; --grid:#e6e6e6; --grid2:#f3f3f3; --card:#fff; }
  * { box-sizing: border-box; }
  html { scrollbar-width: thin; scrollbar-color: var(--line2) transparent; }
  body { margin: 0; background: var(--bg); color: var(--fg); font: 14px/1.5 "Segoe UI Variable Text", "Segoe UI", "Microsoft JhengHei UI", sans-serif; font-variant-numeric: tabular-nums; -webkit-user-select: none; user-select: none; }
  h2 { font-size: 13px; font-weight: 600; margin: 0; }
  .row { display: flex; align-items: center; gap: 12px; padding: 11px 0; border-bottom: 1px solid var(--line); }
  .row:last-child { border-bottom: 0; }
  .k { color: var(--mut); width: 84px; flex: none; }
  .k.ai { display: flex; align-items: center; gap: 8px; color: var(--fg); }
  .k.ai svg { width: 16px; height: 16px; flex: none; }
  .v { flex: 1; min-width: 0; }
  .dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; margin-right: 8px; vertical-align: 1px; background: var(--mut); flex: none; }
  /* 燈用鮮豔的顏色；淺色主題的 --grn / --yel / --red 是給文字用的深色（黃色當燈會變咖啡色） */
  html[data-theme=light] .dot { --grn: #2bb24c; --yel: #f0b400; --red: #e5392b; }
  .hint { color: var(--mut); font-size: 12.5px; }
  .note { color: var(--mut); font-size: 12.5px; }
  .muted { color: var(--mut); } .ok { color: var(--grn); } .bad { color: var(--red); }
  .lk { color: var(--link); text-decoration: underline; text-decoration-color: var(--line2); text-underline-offset: 3px; }
  .lk:hover { text-decoration-color: currentColor; } .lk.end { float: right; }
  .bar { height: 4px; border-radius: var(--rb); background: var(--track); overflow: hidden; }
  .bar i { display: block; height: 100%; border-radius: var(--rb); }
  button { font: inherit; border: 1px solid var(--line2); border-radius: var(--rc); padding: 6px 14px; cursor: pointer; background: var(--btn); color: var(--fg); }
  button:hover { background: var(--hov); }
  button.primary { background: var(--act); color: var(--actfg); border-color: var(--act); }
  :focus-visible { outline: 2px solid var(--focus); outline-offset: 2px; }
  .btns { display: flex; gap: 8px; flex-wrap: wrap; margin-top: 4px; }
  .items .it { display: flex; align-items: center; gap: 0; padding: 9px 0; border-bottom: 1px solid var(--line); }
  .items .it:last-child { border-bottom: 0; }
  .items .it.muted, .items .it.hint { display: block; }
  .items .it .nm { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .items .it .stt { width: 58px; text-align: right; }
  details { color: var(--mut); font-size: 12.5px; } details code { color: var(--fg); word-break: break-all; }
  summary { cursor: pointer; }
  details.list { color: inherit; font-size: inherit; }
  details.list summary { display: flex; justify-content: space-between; padding: 11px 0; list-style: none; }
  details.list summary::after { content: ""; width: 6px; height: 6px; border: solid var(--mut); border-width: 0 1.5px 1.5px 0; transform: rotate(45deg); margin: 6px 3px 0 10px; }
  details.list summary .muted { margin-left: auto; }
  details.list[open] summary::after { transform: rotate(225deg); margin-top: 10px; }
  .sw { justify-content: space-between; } .sw > div:first-child { flex: 1; min-width: 0; }
  .toggle { width: 38px; height: 20px; border-radius: 10px; border: 1px solid var(--mut); position: relative; cursor: pointer; flex: none; }
  .toggle::after { content: ""; position: absolute; top: 3px; left: 3px; width: 12px; height: 12px; border-radius: 50%; background: var(--mut);  }
  .toggle.on { background: var(--act); border-color: var(--act); } .toggle.on::after { left: 21px; background: var(--actfg); }
  select { font: inherit; color: var(--fg); background: var(--btn); border: 1px solid var(--line2); border-radius: var(--rc); padding: 5px 10px; cursor:pointer; }
  select option { background: var(--pop); color: var(--fg); }
  input[type=range] { width: 150px; height: 16px; -webkit-appearance: none; appearance: none; background: transparent; }
  input[type=range]::-webkit-slider-runnable-track { height: 2px; background: var(--mut); }
  input[type=range]::-webkit-slider-thumb { -webkit-appearance: none; width: 14px; height: 14px; margin-top: -6px; border-radius: 50%; background: var(--act); }
  .srow { display: flex; align-items: center; gap: 12px; padding: 7px 0; }
  .srow .nm { width: 18px; flex: none; display: grid; } .srow .nm svg { width: 18px; height: 18px; }
  .srow .bar { flex: 1; } .srow.sum .bar { visibility: hidden; } .srow.sum { color: var(--mut); }
  .srow .val { flex: none; display: flex; justify-content: flex-end; font-size: 13px; }
  .srow .val span { width: 46px; text-align: right; } .srow .val span + span { width: 92px; }
  .srow.src .nm { width: 84px; display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; } .srow.src .val { width: 40px; }
  .whead { display: flex; justify-content: space-between; align-items: center; margin-top: 18px; }
  .leg { display: flex; gap: 12px; font-size: 12px; color: var(--mut); } .leg i { display: inline-block; width: 8px; height: 8px; margin-right: 5px; }
  .week { position: relative; display: flex; align-items: flex-end; gap: 10px; height: 150px; padding-top: 10px; }
  .week .base { position: absolute; left: 0; right: 0; bottom: 23px; border-top: 1px solid var(--line2); pointer-events: none; }
  .week .col { flex: 1; display: flex; flex-direction: column; align-items: center; justify-content: flex-end; height: 100%; gap: 5px; }
  .week .stack { width: 100%; max-width: 24px; display: flex; flex-direction: column-reverse; border-radius: var(--rw); overflow: hidden; }
  .week .val { font-size: 11.5px; color: var(--mut); white-space: nowrap; visibility: hidden; } .week .lbl { font-size: 12px; color: var(--mut); height: 18px; }
  .week .col.today .lbl, .week .col.today .val, .week .col:hover .val { color: var(--fg); visibility: visible; }

  .wtip, .rtip, .qtip { position: absolute; z-index: 3; background: var(--pop); border: 1px solid var(--line2); border-radius: var(--rc); padding: 7px 10px; font-size: 12.5px; white-space: nowrap; pointer-events: none; }
  .wtip { top: 0; display: none; } .wtip .d { color: var(--mut); } .wtip .r { display: flex; justify-content: space-between; gap: 18px; } .wtip i { display: inline-block; width: 8px; height: 8px; margin-right: 6px; }
  .rtip { right: 0; bottom: calc(100% + 4px); display: none; } .qbox { position: relative; } .qbox:hover .rtip { display: block; } .rtip .tk { color: var(--mut); display: inline-block; min-width: 48px; }
  .qtip { top: 0; }
  .ask { position: fixed; inset: 0; z-index: 10; display: grid; place-items: center; padding: 20px; background: var(--veil); }
  .ask .box { width: 100%; max-width: 340px; padding: 20px; border-radius: var(--ra); background: var(--pop); border: 1px solid var(--line2); } .ask .msg { margin-bottom: 16px; } .ask .btns { justify-content: flex-end; }
  .upd { display: flex; align-items: center; gap: 10px; padding: 10px 0; border-bottom: 1px solid var(--line2); margin-bottom: 12px; }
  [data-pane] { display: none; } [data-pane].on { display: block; }
  input.txt { font: inherit; width: 100%; color: var(--fg); background: var(--btn); border: 1px solid var(--line2); border-radius: var(--rc); padding: 8px 10px; margin-top: 8px; -webkit-user-select: text; user-select: text; }
  .wap { cursor: pointer; } .wap .nm { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; } .wap .sig { color: var(--mut); font-size: 12.5px; }
  .qbar { display: flex; justify-content: space-between; padding: 8px 0; }
  .seg { display: flex; border: 1px solid var(--line2); border-radius: var(--rc); overflow: hidden; }
  .seg button { border: 0; border-radius: 0; padding: 4px 12px; background: transparent; color: var(--mut); display: flex; align-items: center; } .seg button + button { border-left: 1px solid var(--line2); }
  .seg button.on { background: var(--sel); color: var(--fg); } .seg svg { width: 16px; height: 16px; }
  .qleg { display: flex; gap: 14px; font-size: 12px; color: var(--mut); } .qleg i { display: inline-block; width: 16px; border-top: 2px solid; vertical-align: 3px; margin-right: 5px; }
  #qplot { position: relative; } #qplot svg { display: block; width: 100%; } #qplot text { font: 11px "Segoe UI", sans-serif; fill: var(--mut); }
  footer { color: var(--mut); font-size: 12.5px; } .fv { display: flex; justify-content: space-between; }
  @media (prefers-reduced-motion: reduce) { * { animation: none !important; transition: none !important; } }
  .card { margin-bottom: 26px; } [data-pane] > h2 { margin: 26px 0 4px; } [data-pane] > h2:first-child { margin-top: 0; } .card > h2 { margin-bottom: 6px; } footer { margin-top: 14px; } .btns.end { margin: 20px 0 12px; } .btns.end button { flex: 1; padding: 6px 4px; }

  :root { --claude:#f0855a; --gemini:#64a8ff; --preview:#000; --veil:rgba(0,0,0,.4); --mut2:var(--mut); }
  html[data-theme=light] { --mut:#535960; --grn:#116a35; --yel:#795300; --red:#b42419; }
  main { padding:0 22px 16px; max-width:560px; margin:0 auto; }
  .tabs { position:sticky; top:0; z-index:4; display:flex; gap:26px; align-items:center; background:var(--bg); border-bottom:1px solid var(--line2); margin-bottom:14px; }
  .tabs button { background:transparent; padding:14px 0 12px; color:var(--mut); border:0; border-radius:0; border-bottom:2px solid transparent; margin-bottom:-1px; }
  .tabs button.on { font-weight:600; border-color:var(--fg); color:var(--fg); }
  .tabs button:hover { color:var(--fg); }
  #theme { margin-left:auto; padding:6px; }
  #theme svg { display:block; width:17px; height:17px; }
  #top { display:flex; align-items:center; gap:12px; font-size:13px; padding:4px 0 12px; }
  #hero { display:flex; align-items:center; gap:8px; color:var(--mut); flex:1; min-width:0; }
  #reft { color:var(--mut); }
  #ref { border:0; padding:0; background:transparent; }
  #ref.busy { color:var(--mut); text-decoration:none; cursor:default; }
  .agy { margin-top:14px; } .agy.one .q { grid-column:1/-1; }
  #hero svg { width:17px; height:17px; }
  #hero strong { color:var(--fg); }
  .quota { margin:0; }
  .quota .row { border-top:1px solid var(--line); border-bottom:0; padding:16px 0; }
  .identity { display:grid; align-items:center; grid-template-columns:24px auto; }
  .quota .k { width:auto; font-size:16px; font-weight:600; grid-column:2; }
  .lamp3 { display:contents; }
  .lamp3 .dot { grid-area:1/1; width:13px; height:13px; margin:0; }
  .lamp3 .off { background:transparent; border:1.5px solid var(--mut); }
  .as { grid-column:2; color:var(--mut); font-size:13px; }
  .review + .as { color:var(--yel); font-weight:600; }
  .error + .as { color:var(--red); font-weight:600; }
  .qbox { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:16px; }
  .q:only-child { grid-column:1/-1; }
  .q { display:grid; grid-template-columns:auto 1fr; align-items:baseline; gap:6px 2px; }
  .ql, .qt { font-size:12.5px; color:var(--mut); }
  .qt { grid-area:3/1/4/3; }
  .q .bar { grid-area:2/1/3/3; }
  .qp { text-align:right; white-space:nowrap; font-size:20px; font-weight:600; line-height:1.2; }
  .wk:not(.high) .bar i { opacity:.65; }
  .high .qp { color:var(--red); }
  .quota .v { overflow-wrap:anywhere; }
  .quota .btns button { padding:5px 10px; }
  .quota .row:first-child .rtip { top:100%; bottom:auto; }
  [data-pane=status] .card { margin-bottom:0; }
  [data-pane=status] .card:not(.quota) { border-top:1px solid var(--line2); padding:6px 0; }
  #items summary, .group > summary { font-weight:600; }
  #items summary .muted { font-weight:400; }
  .group { border-bottom:1px solid var(--line2); }
  .group > summary { padding:12px 0; }
  [data-pane=status] #items:first-child { border-top:0; padding-top:0; }
  .group .card { margin:0; }
  .group .row { padding:8px 0; }
  .group select { max-width:58%; }
  #animbox { padding-bottom:8px; }
  .seg button:focus-visible, .tabs button:focus-visible { outline-offset:-3px; }
  :focus-visible { scroll-margin-block:64px 8px; }
  .toggle { padding:0; background:transparent; }
  .toggle:hover { border-color:var(--fg); }
  .week:hover .col:not(:hover) .stack { opacity:.45; }
  .wap { width:100%; text-align:left; background:transparent; border:0; border-bottom:1px solid var(--line); }

  .identity { width:116px; flex:none; }
  .quota .k { gap:6px; }
  .quota .row { padding:15px 0; }
  @media(max-width:405px) {
    .quota .row { display:block; }
    .identity { width:auto; grid-template-columns:24px auto 1fr; margin-bottom:8px; }
    .as { grid-column:3; text-align:right; }
  }
</style></head>
<body><main><nav class="tabs"><button data-tab="status">狀態</button><button data-tab="stats">統計</button><button data-tab="wifi">WiFi</button><button data-tab="settings">設定</button><button id="theme"></button></nav><div id="upd"></div><section data-pane="status"><div id="top"><div id="hero"></div><div id="reft" role="status"></div><button id="ref" class="lk" data-cmd="refresh">重新整理</button></div><div class="card quota"><div class="row"><div class="identity"><div class="k ai">${LOGOS.claude}<span class="an">Claude</span></div><div class="lamp3" data-as="claude"></div></div><div class="v" id="quota"></div></div><div class="row"><div class="identity"><div class="k ai">${LOGOS.chatgpt}<span class="an">ChatGPT</span></div><div class="lamp3" data-as="chatgpt"></div></div><div class="v" id="q_chatgpt"></div></div><div class="row"><div class="identity"><div class="k ai">${LOGOS.gemini}<span class="an">Gemini</span></div><div class="lamp3" data-as="gemini"></div></div><div class="v" id="q_gemini"></div></div></div><div class="card"><div class="row"><div class="k">螢幕</div><div class="v" id="serial"></div></div><div class="row"><div class="k">韌體</div><div class="v" id="fw"></div></div></div><div class="card items" id="items"></div></section><section data-pane="stats"><div class="card" id="stats"></div><div class="card" id="usrc" style="display:none"></div>
  <div class="card" id="qcard"><h2>額度變化</h2><div class="qbar"><div class="seg" id="qai"></div><div class="seg"><button data-qd="1">24 小時</button><button data-qd="7">7 天</button></div></div><div class="qleg" id="qleg"></div><div id="qplot"></div></div></section>
  <section data-pane="wifi"><div id="wifibox"></div><div class="note">連上後螢幕接充電器也能顯示，要跟電腦在同一個網路。只支援 2.4 GHz；麥克風要插 USB。</div></section>
  <section data-pane="settings">
  <details class="group list"><summary>偵測</summary><div class="card"><div class="row sw"><div>Claude Code<div class="hint" id="ccst"></div></div><button class="toggle" role="switch" id="cc"></button></div><div class="row sw"><div>網頁版<div class="hint" id="extst"></div></div><button class="toggle" role="switch" id="ext"></button></div><div class="row sw"><div>claude.ai 對話狀態<div class="hint" id="chatsyncst"></div></div><button class="toggle" role="switch" id="chatsync"></button></div></div>
  </details><details class="group list" open><summary>螢幕</summary><div class="card" id="scrset"></div>
  <div class="card"><div class="row sw"><div>螢幕保護<div class="hint">待命後顯示時鐘</div></div><select id="saver"><option value="0">關閉</option><option value="30s">30 秒</option><option value="1">1 分鐘</option><option value="3">3 分鐘</option><option value="5">5 分鐘</option><option value="10">10 分鐘</option><option value="15">15 分鐘</option><option value="30">30 分鐘</option><option value="60">1 小時</option></select></div>
  <div class="row sw"><div>額度重置提醒<div class="hint"><a href="#" class="lk" data-cmd="toast-test">測試</a></div></div><select id="remind"><option value="0">關閉</option><option value="50">用量 ≥ 50%</option><option value="80">用量 ≥ 80%</option><option value="90">用量 ≥ 90%</option><option value="100">用完時</option></select></div></div>
  </details><details class="group list"><summary>螢幕角色</summary><div class="card" id="animbox"></div>
  </details><details class="group list"><summary>程式與外觀</summary><div class="card"><div class="row sw"><div>外觀</div><div class="seg"><button data-theme-set="light">淺色</button><button data-theme-set="dark">深色</button></div></div><div class="row sw"><div>開機自動執行</div><button class="toggle" role="switch" id="auto"></button></div><div class="row sw"><div>檢查更新<div class="hint" id="updst"></div></div><button class="toggle" role="switch" id="updchk"></button></div></div>
  </details><div class="btns end"><button id="demo">播放測試畫面</button><button id="hide">隱藏視窗</button><button id="quit">結束程式</button></div>
  <div class="items" id="dbgbox"></div>
  <footer>關閉視窗只會隱藏，從系統匣圖示可以再打開。<div class="fv"><span id="ver"></span><span id="copy"></span></div></footer></section></main></body>`;
    const showTab = (t) => {
      document.querySelector("main").scrollTop = 0;
      window.scrollTo(0, 0);
      if (!document.querySelector(`[data-pane="${t}"]`)) t = "status";
      for (const el of document.querySelectorAll("[data-tab]")) el.classList.toggle("on", el.dataset.tab === t);
      for (const el of document.querySelectorAll("[data-pane]")) el.classList.toggle("on", el.dataset.pane === t);
      try { localStorage.setItem("aimonTab", t); } catch (_) {}
    };
    for (const el of document.querySelectorAll("[data-tab]")) el.onclick = () => showTab(el.dataset.tab);
    document.addEventListener("keydown", e => {
      if (e.target.matches(".wap") && ["Enter", " "].includes(e.key)) {
        e.preventDefault();
        e.target.click();
      }
    });
    let tab = "status";
    try { tab = localStorage.getItem("aimonTab") || tab; } catch (_) {}
    showTab(tab);
    let th = "dark";
    try { th = localStorage.getItem("aimonTheme") || th; } catch (_) {}
    document.getElementById("theme").onclick = () => setTheme(document.documentElement.dataset.theme === "light" ? "dark" : "light");
    setTheme(th);
    for (const b of document.querySelectorAll("[data-theme-set]")) b.onclick = () => setTheme(b.dataset.themeSet);
    document.getElementById("demo").onclick = () => window.aimonCmd("demo");
    document.getElementById("hide").onclick = () => window.aimonCmd("hide");
    document.getElementById("quit").onclick = async () => { if (await ask("結束後螢幕會停止更新，確定要結束嗎？", "結束") && await window.aimonCmd("quit") === "flashing")
        ask("正在更新螢幕韌體，現在結束會讓螢幕停在寫到一半。請等更新完成後再結束。", "知道了"); };
    document.addEventListener("click", async (e) => {
      const b = e.target.closest("[data-cmd]");
      if (!b) return;
      e.preventDefault();
      const c = b.getAttribute("data-cmd");
      if (c.startsWith("anim-del:") && !(await ask("要刪除這個動畫嗎？螢幕會改回 Clawd。", "刪除"))) return;
      if (c === "appupdate" && !(await ask("會下載新版、驗證後自動換掉目前的程式並重新開啟（設定會保留）。要開始嗎？", "更新"))) return;
      // 按鈕送的是 fwupdate:<埠>（指定哪塊螢幕），以前只比對 "fwupdate"，確認框不會出現、一按就開始燒
      if (c === "fwupdate" || c === "fwretry" || c.startsWith("fwupdate:")) {
        const port = c === "fwretry" ? b.dataset.port : c.slice("fwupdate:".length), who = port ? `${scrNames[port] || "螢幕"}（${port}）` : "螢幕";
        const viaWifi = port.startsWith("WiFi");
        if (!(await ask(`要更新${who}的韌體嗎？更新時螢幕會重新開機，大約 30 秒。過程中請不要拔掉${viaWifi ? "螢幕的電源" : " USB"}。`, "更新"))) return;
      }
      window.aimonCmd(c).then(render);
    });
    // 每塊螢幕的方向 / 亮度 / 外接 LED（scrset 裡的欄位帶 data-scr = 螢幕的 key）
    document.addEventListener("change", (e) => {
      const el = e.target.closest("[data-scr]");
      if (el) window.aimonCmd(`scr:${el.dataset.scr}:${el.dataset.k}:${el.value}`).then(render);
    });
    document.getElementById("remind").onchange = (e) => { window.aimonCmd("remind:" + e.target.value).then(render); };
    document.getElementById("saver").onchange = (e) => { window.aimonCmd("saver:" + e.target.value).then(render); };
    document.getElementById("cc").onclick = (e) => {
      const on = e.currentTarget.classList.contains("on");
      window.aimonCmd(on ? "cc-off" : "cc-on").then(render);
    };
    document.getElementById("ext").onclick = (e) => {
      const on = e.currentTarget.classList.contains("on");
      window.aimonCmd(on ? "ext-off" : "ext-on").then(render);
    };
    document.getElementById("auto").onclick = (e) => {
      const on = e.currentTarget.classList.contains("on");
      window.aimonCmd(on ? "autostart-off" : "autostart-on").then(render);
    };
    document.getElementById("updchk").onclick = (e) => {
      const on = e.currentTarget.classList.contains("on");
      window.aimonCmd(on ? "updchk-off" : "updchk-on").then(render);
    };
    document.getElementById("chatsync").onclick = (e) => {
      const on = e.currentTarget.classList.contains("on");
      window.aimonCmd(on ? "chatsync-off" : "chatsync-on").then(render);
    };
  }

  var scrNames = {}; // 埠 → 螢幕種類（render 時更新）

  // 淺色 / 深色：顏色都是 CSS 變數，換 html 的 data-theme 就好；額度曲線的 SVG 也用變數，不用重畫
  const SUN = `<svg viewBox="0 0 24 24" style="fill:none;stroke:currentColor" stroke-width="2" stroke-linecap="round"><circle cx="12" cy="12" r="4.5"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/></svg>`;
  const MOON = `<svg viewBox="0 0 24 24" style="fill:none;stroke:currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z"/></svg>`;
  function setTheme(t) {
    t = t === "light" ? "light" : "dark";
    document.documentElement.dataset.theme = t;
    try { localStorage.setItem("aimonTheme", t); } catch (_) {}
    const b = document.getElementById("theme");
    b.innerHTML = t === "light" ? MOON : SUN;
    b.title = b.ariaLabel = t === "light" ? "切換成深色" : "切換成淺色";
    for (const x of document.querySelectorAll("[data-theme-set]")) x.classList.toggle("on", x.dataset.themeSet === t);
  }

  // 頁面內的確認框：WebView2 內建的 confirm() 是固定寬度，視窗窄時右半邊（含「確定」）會被切掉
  function ask(msg, ok) {
    return new Promise((resolve) => {
      const d = document.createElement("div");
      d.className = "ask";
      d.innerHTML = `<div class="box"><div class="msg"></div><div class="btns"><button data-a="0">取消</button><button class="primary" data-a="1"></button></div></div>`;
      d.querySelector(".msg").textContent = msg;
      d.querySelector('[data-a="1"]').textContent = ok || "確定";
      const done = (v) => { d.remove(); document.removeEventListener("keydown", key, true); resolve(v); };
      const key = (e) => { if (e.key === "Escape") done(false); else if (e.key === "Enter") done(true); };
      d.addEventListener("click", (e) => {
        e.stopPropagation();
        const a = e.target.closest("[data-a]");
        if (a) done(a.dataset.a === "1");
        else if (e.target === d) done(false);
      });
      document.addEventListener("keydown", key, true);
      document.body.appendChild(d);
      d.querySelector('[data-a="1"]').focus();
    });
  }

  function fmtLeft(epoch) {
    if (!epoch) return "";
    let s = epoch - Math.floor(Date.now() / 1000);
    if (s <= 0) return "";
    const d = Math.floor(s / 86400), h = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60);
    return d ? `${d} 天 ${h} 小時` : h ? `${h} 小時 ${m} 分` : `${m} 分`;
  }
  // 精確的重置時間：今天 / 明天 15:30，再遠寫 11/14（五）17:00
  function fmtAt(epoch) {
    if (!epoch) return "";
    const t = new Date(epoch * 1000), n = new Date();
    const hm = String(t.getHours()).padStart(2, "0") + ":" + String(t.getMinutes()).padStart(2, "0");
    const d0 = new Date(n.getFullYear(), n.getMonth(), n.getDate()), d1 = new Date(t.getFullYear(), t.getMonth(), t.getDate());
    const dd = Math.round((d1 - d0) / 86400000);
    if (dd === 0) return "今天 " + hm;
    if (dd === 1) return "明天 " + hm;
    return `${t.getMonth() + 1}/${t.getDate()}（${"日一二三四五六"[t.getDay()]}）${hm}`;
  }
  // 一家 AI 的額度：短週期、長週期（本週 / 30 天，長條淡一點）左右各一組，都直接寫重置的時刻
  let qRed = 90;   // 額度變紅的門檻（設定的「額度重置提醒」，0 = 不變紅），render 時更新
  function quotaBlock(ai, sl, p5, r5, wl, pw, rw) {
    const line = (lb, p, r, wk) => {
      const left = fmtLeft(r), c = qRed > 0 && p >= qRed ? "var(--red)" : BRAND[ai] || "var(--mut)";
      return `<div class="q${wk ? " wk" : ""}${qRed > 0 && p >= qRed ? " high" : ""}"><span class="ql">${H(lb)}</span><b class="qp">${Math.round(p)}%</b><span class="qt">${left ? fmtAt(r).replace(/（.）/, " ") + " 重置" : r ? "等待更新" : "重置時間未知"}</span><div class="bar"><i style="width:${Math.min(100, p)}%;background:${c}"></i></div></div>`;
    };
    let h = "", tip = "";
    if (p5 >= 0) { h += line(sl, p5, r5, false); if (r5) tip += `<div><span class="tk">${sl}</span>${Math.round(p5)}%，${fmtAt(r5)} 重置</div>`; }
    if (pw >= 0) { h += line(wl, pw, rw, p5 >= 0); if (rw) tip += `<div><span class="tk">${wl}</span>${Math.round(pw)}%，${fmtAt(rw)} 重置</div>`; }
    return `<div class="qbox">${h}${tip ? `<div class="rtip">${tip}</div>` : ""}</div>`;
  }

  async function render() {
    let s;
    try { s = JSON.parse(await window.aimonStatus()); } catch (e) { return; }
    // 下面每秒重建對話清單與按鈕：記住鍵盤焦點在哪個控制項，重建後放回去
    const active = document.activeElement || document.body;
    const container = active.closest(".v, #items, #dbgbox, #upd");
    const controls = "button, a, summary";
    const pos = container ? [...container.querySelectorAll(controls)].indexOf(active) : -1;
    const expanded = container?.querySelector("details")?.open;
    qRed = s.remindAt ?? 90;
    const $ = (id) => document.getElementById(id);
    $("ver").textContent = "版本 " + s.version;
    $("copy").textContent = "© " + s.releaseYear + " " + s.author;

    // 螢幕可以同時接好幾個；還沒回應的埠（可能是其他 USB 裝置）只在沒有任何螢幕時顯示
    const BOARD = { c3: "1.28 吋 LCD", s3a175: "1.75 吋 AMOLED" };
    const allScr = s.screens || [], scr = allScr.filter((x) => x.verified);
    scrNames = Object.fromEntries(scr.map((x) => [x.port, BOARD[x.hw || "c3"] || x.hw])); // 更新韌體的確認框用（textContent，不用跳脫）
    $("serial").innerHTML = scr.length
      ? scr.map((x) => `<div><span class="dot" style="background:var(--grn)"></span>${H(BOARD[x.hw || "c3"] || x.hw)}（${H(x.port)}）</div>`).join("")
      : allScr.length
        ? `<span class="dot" style="background:var(--yel)"></span>已連線（${H(allScr.map((x) => x.port).join("、"))}）<div class="hint">尚未收到螢幕回覆（已收到 ${allScr.reduce((n, x) => n + (x.rx || 0), 0)} bytes）</div>`
        : `<span class="dot" style="background:var(--red)"></span>未偵測到<div class="hint">用 USB 線插上螢幕即可，會自動連線。若燒錄工具或 Chrome 擴充功能正在使用序列埠，請先關閉。</div>`;

    renderHero(s);
    renderRefresh(s.refresh || {});

    const q = s.quota;
    if (s.login === "out") {
      $("quota").innerHTML = `<span class="dot" style="background:var(--yel)"></span>尚未登入
        <div class="hint">建議用電子郵件登入，Google 登入可能受限。登入後會自動查詢額度。</div>
        <div class="btns" style="margin-top:10px"><button class="primary" id="login">登入 Claude</button></div>`;
      $("login").onclick = () => window.aimonCmd("login");
    } else if (q && q.p5 >= 0) {
      $("quota").innerHTML = quotaBlock("claude", "5 小時", q.p5, q.r5, "本週", q.pw, q.rw);
    } else if (s.usageErr && s.usageTmp) {
      $("quota").innerHTML = `<span class="dot" style="background:var(--yel)"></span>claude.ai 暫時沒有回應
        <div class="hint">${H(s.usageErr)}，稍後會自動再試。</div>
        <div class="btns" style="margin-top:8px"><button id="retry">重新讀取</button></div>`;
      $("retry").onclick = () => window.aimonCmd("poll");
    } else if (s.usageErr) {
      $("quota").innerHTML = `<span class="dot" style="background:var(--red)"></span>讀取失敗
        <div class="hint">已登入，但讀不到用量。請把這段截圖給開發者：</div>
        <details open><summary>詳細資訊</summary><code>${s.usageErr.replace(/[<&]/g, "")}</code></details>
        <div class="btns" style="margin-top:8px"><button id="retry">重新讀取</button><button id="login">重新登入</button></div>`;
      $("retry").onclick = () => window.aimonCmd("poll");
      $("login").onclick = () => window.aimonCmd("login");
    } else {
      $("quota").innerHTML = `<span class="muted">${s.login === "in" ? "讀取中…" : "檢查登入狀態中…"}</span>`;
    }

    // ChatGPT / Gemini
    const P = s.providers || {};
    for (const ai of ["chatgpt", "gemini"]) {
      const p = P[ai] || {}, name = NAMES[ai], el = $("q_" + ai);
      const q = p.quota;
      if (!p.available) { el.innerHTML = `<span class="muted">無法使用（內建瀏覽器未啟動）</span>`; continue; }
      if (q && (q.p5 >= 0 || q.pw >= 0)) {
        // cached = 重開後還沒讀到、快取又沒存週期（1.13.35 以前存的）：不知道是哪個週期，寫「上次用量」、不顯示第二個額度
        const wl = p.wlabel || "本週";
        if (p.cached) {   // 不知道是哪個週期（舊快取）：寫「上次用量」、只顯示一條
          const main = q.p5 >= 0 ? q.p5 : q.pw;
          el.innerHTML = quotaBlock(ai, "上次用量", main, q.p5 >= 0 ? q.r5 : q.rw, "", -1, 0);
        } else if (q.p5 >= 0) el.innerHTML = quotaBlock(ai, p.slabel || "5 小時", q.p5, q.r5, wl, q.pw, q.rw);
        else el.innerHTML = quotaBlock(ai, wl, q.pw, q.rw, "", -1, 0);
      } else if (p.login === "out") {
        el.innerHTML = `<span class="dot" style="background:var(--yel)"></span>尚未登入
          <div class="btns" style="margin-top:8px"><button class="primary" data-cmd="login:${ai}">登入 ${name}</button></div>`;
      } else if (p.err) {
        el.innerHTML = `<span class="dot" style="background:var(--red)"></span>${H(p.err)}
          <details><summary>詳細資訊（截圖給開發者）</summary><code>${(p.diag || "").replace(/[<&]/g, "")}</code></details>
          <div class="btns" style="margin-top:8px"><button data-cmd="refresh">重新讀取</button><button data-cmd="login:${ai}">開啟 ${name}</button></div>`;
      } else {
        el.innerHTML = `<span class="muted">${p.login === "in" ? "讀取中…" : "檢查登入狀態中…"}</span>
          <div class="btns" style="margin-top:8px"><button data-cmd="login:${ai}">登入 / 開啟 ${name}</button></div>`;
      }
    }

    // Antigravity 的額度跟 Gemini 網頁是兩份：讀得到才多一行
    const ag = s.agy;
    if (ag) $("q_gemini").insertAdjacentHTML("beforeend", `<div class="agy${ag.p5 >= 0 ? "" : " one"}">${quotaBlock("gemini", "Antigravity 5 小時", ag.p5, ag.r5, "Antigravity 本週", ag.pw, ag.rw)}</div>`);

    // 螢幕韌體（每個螢幕一行）
    const fw = s.firmware || {};
    const less = (a, b) => { const x = (a || "0").split(".").map(Number), y = (b || "0").split(".").map(Number); for (let i = 0; i < 3; i++) { if ((x[i] || 0) !== (y[i] || 0)) return (x[i] || 0) < (y[i] || 0); } return false; };
    if (fw.running) {
      $("fw").innerHTML = `${fw.port ? fw.port + "：" : ""}${fw.msg || "更新中…"} ${fw.progress}%<div class="bar"><i style="width:${fw.progress}%;background:var(--blue)"></i></div><div class="hint">請不要拔掉${(fw.port || "").startsWith("WiFi") ? "螢幕的電源" : " USB"}</div>`;
    } else if (fw.err) {
      $("fw").innerHTML = `<span class="bad">更新失敗：${H(fw.err)}</span><div class="btns" style="margin-top:8px"><button data-cmd="fwretry" data-port="${H(fw.port || "")}">再試一次</button></div>`;
    } else if (fw.msg) {
      $("fw").innerHTML = `<span class="ok">${fw.msg}</span>`;
    } else if (!scr.length) {
      $("fw").innerHTML = `<span class="muted">內建 ${fw.bundled}</span>`;
    } else {
      $("fw").innerHTML = scr.map((x) => {
        const who = scr.length > 1 ? `<span class="muted">${H(x.port)}：</span>` : "", dev = H(x.fw || "");
        if (x.net && !x.ota) return `<div>${who}${dev}${less(dev, fw.bundled) ? ` <span class="muted">可更新到 ${fw.bundled}</span>` : ""} <span class="muted">這版要插 USB 更新一次，之後可以經 WiFi 更新</span></div>`;
        return !dev || less(dev, fw.bundled)
          ? `<div>${who}${dev ? dev : "舊版"} <span class="muted">可更新到 ${fw.bundled}</span>
              <div class="btns" style="margin:6px 0 4px"><button class="primary" data-cmd="fwupdate:${H(x.port)}">更新${scr.length > 1 ? " " + H(x.port) : "螢幕韌體"}</button></div></div>`
          : `<div>${who}${dev} <span class="muted">已是最新</span> <a href="#" class="lk end" data-cmd="fwupdate:${H(x.port)}">重新寫入</a></div>`;
      }).join("");
    }
    renderScreenSettings(scr, BOARD);
    renderAnim(s.anim || {}, scr);
    renderWifi(s, BOARD);

    const items = s.items || [];
    const esc = (t) => String(t).replace(/[<&]/g, "");
    // Claude Code 對話、Claude App 背景對話（app:claude:bg:）用對話名稱
    const name = (it) => it.key.startsWith("cc:") || it.key.includes(":bg:") ? esc((it.buttons || [])[0] || "Claude Code") : (NAMES[it.ai] || it.ai);
    const dbgOpen = !!($("dbg") && $("dbg").open);   // 每次重畫都會重建：記住除錯資訊是否展開
    const listOpen = !$("itemlist") || $("itemlist").open;
    const busy = items.filter((it) => it.st !== "idle").length;
    $("items").innerHTML = items.length
      ? `<details class="list" id="itemlist"${listOpen ? " open" : ""}><summary><span>${items.length} 個對話</span><span class="muted">${busy ? busy + " 個進行中或待處理" : "都在待命"}</span></summary>` + items.map((it) => {
          const [src] = it.key.split(":");
          return `<div class="it"><span class="dot" style="background:${COL[it.st]}"></span><span class="nm">${name(it)}</span><span class="muted">${SRC[src] || src}${it.focused ? "，前景" : ""}</span><span class="stt">${ST[it.st] || it.st}</span></div>`;
        }).join("") + `</details>`
      : `<div class="it muted">目前沒有偵測到 AI App 或 AI 網頁。<br>打開 Claude 桌面 App；網頁版要先裝瀏覽器擴充功能（設定分頁）。</div>`;
    // 網頁版沒裝擴充功能時偵測不到：講清楚，不然會以為壞掉
    const ex = s.extension || {};
    if (ex.enabled && !ex.connected) $("items").innerHTML += `<div class="it hint">用 Gemini、claude.ai、chatgpt.com 網頁的話，要先裝瀏覽器擴充功能才偵測得到（設定分頁 → 網頁版）。</div>`;
    // 除錯資訊集中在最下面一個：畫面偵測的狀態 + 每個項目讀到的按鈕（Claude Code 沒有按鈕，不列）
    const btns = items.filter((it) => !it.key.startsWith("cc:") && !it.key.includes(":bg:"))
      .map((it) => `${name(it)}：${(it.buttons || []).map(esc).join(" | ") || "（沒有）"}`);
    $("dbgbox").innerHTML = `<details id="dbg" style="padding:8px 0 10px"${dbgOpen ? " open" : ""}><summary>除錯資訊</summary>
      <code>${esc(s.monitor || "偵測程式尚未回報")}${btns.length ? "<br><br>偵測到的按鈕<br>" + btns.join("<br>") : ""}</code></details>`;

    renderStats(s);
    renderSources(s);
    qStatus = s;
    if (document.querySelector('[data-pane="stats"]').classList.contains("on")) loadQHist(false);
    const cc = s.claudeCode || {};
    $("cc").classList.toggle("on", !!cc.installed);
    let ccs = "";
    if (cc.err) ccs = `<span class="bad">${cc.err}</span>`;
    else if (cc.msg && cc.msg.startsWith("失敗")) ccs = `<span class="bad">${cc.msg}</span>`;
    else if (cc.installed) ccs = cc.sessions ? `<span class="ok">偵測到 ${cc.sessions} 個 Claude Code 工作階段</span>` : (cc.msg || "已連接，等待 Claude Code 啟動（已開著的請重新啟動）");
    $("ccst").innerHTML = ccs;
    renderExt(s.extension || {});
    $("auto").classList.toggle("on", !!s.autostart);
    const cs = s.chatSync || {};
    $("chatsync").classList.toggle("on", !!cs.enabled);
    // 說明這個開關讀什麼（標題與時間，不讀內容），以及最近一次讀得到嗎
    $("chatsyncst").textContent = !cs.enabled ? "關閉：Code 模式時聊天的燈不亮，切回聊天模式才補上"
      : "只讀取聊天標題和時間，讓 Code 模式也能亮燈" +
        (cs.failing ? "。最近讀不到（" + Number(cs.status || 0) + "），先用畫面偵測" : "");
    renderAppUpdate(s.appUpdate || {}, s.version);
    const sv = $("saver");
    if (document.activeElement !== sv) {
      const v = s.saverSec ? s.saverSec + "s" : String(s.saverMin ?? 5);
      if (![...sv.options].some((o) => o.value === v)) sv.add(new Option(v + " 分鐘", v));
      sv.value = v;
    }
    const rm = $("remind");
    if (document.activeElement !== rm) {
      const v = String(s.remindAt ?? 90);
      if (![...rm.options].some((o) => o.value === v)) rm.add(new Option("用量 ≥ " + v + "%", v));
      rm.value = v;
    }
    for (const input of document.querySelectorAll(".sw select, .sw input")) {
      const label = input.closest(".sw").firstElementChild.firstChild;
      if (label) input.ariaLabel = label.textContent.trim();
    }
    for (const b of document.querySelectorAll(".toggle")) {
      b.setAttribute("aria-checked", b.classList.contains("on"));
      b.ariaLabel = b.previousElementSibling.firstChild.textContent;
    }
    if (pos >= 0 && !active.isConnected) {
      const next = container.querySelectorAll(controls)[pos];
      if (next && next.textContent === active.textContent) {
        if (next.matches("summary") && expanded !== undefined) next.parentElement.open = expanded;
        next.focus({preventScroll:true});
      }
    }
  }

  // 狀態分頁：最上面寫螢幕現在顯示哪一家；下面每家各一盞燈，取那家所有對話裡最需要注意的一項
  // （不能照螢幕的狀態：螢幕可能正顯示你在看的待命對話，同一家另一個對話卻在生成）
  let heroSig = "";
  function renderHero(s) {
    const f = s.frame || {}, ai = f.ai, el = document.getElementById("hero");
    const connected = (s.screens || []).some(x => x.verified);
    const PRI = ["review", "error", "working", "done", "idle"], states = {};
    for (const a of ["claude", "chatgpt", "gemini"]) {
      const l = (s.items || []).filter((x) => x.ai === a).map((x) => x.st);
      states[a] = PRI.find((x) => l.includes(x)) || (ai === a ? f.st : "");
    }
    const sig = JSON.stringify([states, ai, connected]);
    if (sig === heroSig) return;
    heroSig = sig;
    el.innerHTML = `<svg viewBox="0 0 20 20" aria-hidden="true" style="stroke:currentColor;fill:none;stroke-width:1.5"><rect x="2" y="3" width="16" height="11" rx="1.5"/><path d="M10 14v3M6 17h8"/></svg>` +
      (connected ? `螢幕顯示 <strong>${ai && ai !== "none" ? NAMES[ai] || H(ai) : "待命"}</strong>` : "螢幕未連線");
    for (const e of document.querySelectorAll("[data-as]")) {
      const a = e.dataset.as, st = states[a];
      e.innerHTML = `<span class="dot ${st || "off"}" style="${st ? "background:" + (COL[st] || "var(--mut)") : ""}"></span><span class="as">${st ? ST[st] || H(st) : "未偵測到"}</span>`;
    }
  }

  // 「重新整理」：讀取中、讀完了直接寫在按鈕上（不藏按鈕，鍵盤焦點才不會不見；這時再按程式會忽略），沒讀到的寫在左邊
  function renderRefresh(r) {
    const b = document.getElementById("ref"), msg = document.getElementById("reft");
    const set = (el, t) => { if (el.textContent !== t) el.textContent = t; };
    set(b, r.running ? "讀取中…" : r.ok ? "已更新" : "重新整理");
    b.classList.toggle("busy", !!(r.running || r.ok));
    set(msg, r.err || "");
  }

  // 網頁版擴充功能：開關、連線狀態、沒裝時的安裝步驟
  function renderExt(x) {
    document.getElementById("ext").classList.toggle("on", !!x.enabled);
    const link = (cmd, t) => `<a href="#" data-cmd="${cmd}" class="lk">${t}</a>`;
    let h = "";
    if (!x.enabled) h = "";
    else if (x.connected) h = `<span class="ok">擴充功能已連線</span>${x.tabs ? `，${x.tabs} 個 AI 分頁` : "，目前沒有開著 AI 網頁"}`;
    else h = `<span style="color:var(--yel)">還沒裝</span><br>
      1. 打開 <b>chrome://extensions</b>，開「開發人員模式」<br>
      2. 「載入未封裝項目」→ 選 ${link("ext-folder", "這個資料夾")}`;
    document.getElementById("extst").innerHTML = h;
  }

  // 電腦端新版：上方提示列（有新版 / 下載中 / 失敗原因），設定分頁的「檢查更新」開關與上次檢查結果
  let updSig = "";
  function renderAppUpdate(u, cur) {
    const esc = (t) => String(t || "").replace(/[<&]/g, "");
    let h = "";
    if (u.running || u.msg) {
      h = `<div class="upd"><div class="v">更新到 ${esc(u.latest)}：${esc(u.msg || "下載中…")} ${u.progress || 0}%
        <div class="bar"><i style="width:${u.progress || 0}%;background:var(--blue)"></i></div></div></div>`;
    } else if (u.err) {
      h = `<div class="upd err"><div class="v"><span class="bad">更新失敗：${esc(u.err)}</span><div class="hint">目前的版本 ${esc(cur)} 照常執行</div></div>
        ${u.latest ? `<button class="primary" data-cmd="appupdate">再試一次</button>` : ""}</div>`;
    } else if (u.latest) {
      h = `<div class="upd"><div class="v">有新版 <b>${esc(u.latest)}</b><div class="hint">目前 ${esc(cur)}，設定會保留</div></div>
        <button class="primary" data-cmd="appupdate">更新</button></div>`;
    }
    if (h !== updSig) { updSig = h; document.getElementById("upd").innerHTML = h; }
    document.getElementById("updchk").classList.toggle("on", !!u.enabled);
    let st = "";
    if (!u.enabled) st = "";
    else if (u.checking) st = "檢查中…";
    else if (u.checkErr) st = `<span class="bad">上次檢查失敗：${esc(u.checkErr)}</span>，<a href="#" data-cmd="appcheck" class="lk">再檢查</a>`;
    else if (u.checked) {
      const t = new Date(u.checked * 1000);
      st = `${u.latest ? `有新版 ${esc(u.latest)}` : "已是最新版"}，<a href="#" data-cmd="appcheck" class="lk">檢查</a>`;
    } else st = `<a href="#" data-cmd="appcheck" class="lk">立即檢查</a>`;
    document.getElementById("updst").innerHTML = st;
  }

  // 螢幕的方向（AMOLED 多一個「自動」）、亮度、外接 LED，每塊各自記住。
  // 只接一塊時直接顯示它的設定；接好幾塊時上面多一個選單選要調哪一塊，下面只顯示那一塊。
  // 螢幕有增減才重建，平常只更新沒在操作的欄位
  let scrSig = "", scrSel = "";
  function renderScreenSettings(scr, BOARD) {
    const box = document.getElementById("scrset");
    if (!scr.some((x) => x.key === scrSel)) scrSel = scr.length ? scr[0].key : "";
    const sig = scr.map((x) => `${x.key}|${x.hw}|${x.port}|${x.net}`).join(",");
    if (sig !== scrSig) {
      scrSig = sig;
      const pick = scr.length > 1
        ? `<div class="row sw"><div>螢幕</div>
            <select id="scrpick">${scr.map((x) => `<option value="${H(x.key)}">${H(BOARD[x.hw || "c3"] || x.hw)}（${H(x.port)}）</option>`).join("")}</select></div>`
        : "";
      box.innerHTML = scr.length ? pick + scr.map((x) => {
        const hw = x.hw || "c3", k = H(x.key), amoled = hw === "s3a175";
        const rot = (amoled ? `<option value="auto">自動</option>` : "") +
          [0, 1, 2, 3].map((r) => `<option value="${r}">${r * 90}°</option>`).join("");
        const pin = amoled ? "接 GPIO16" : "接 RX 腳";
        return `<div data-blk="${k}">
          <div class="row sw"><div>螢幕亮度</div><input type="range" data-scr="${k}" data-k="bri" min="10" max="255" step="5"></div>
          <div class="row sw"><div>螢幕方向</div>
            <select data-scr="${k}" data-k="rot">${rot}</select></div>
          ${amoled ? `<div class="row sw"><div>麥克風<div class="hint" ${x.net ? 'style="color:var(--yel)">WiFi 連線時不能用，要插 USB' : ">Win+H 語音輸入"}</div>
              <div class="hint bad" data-micx="${k}" style="display:none">上次當機，這次先不開（重插 USB 再試）</div></div>
            <select data-scr="${k}" data-k="mic"><option value="0">關閉</option><option value="1">開啟</option></select></div>
          <div class="row sw"><div>麥克風增益</div>
            <select data-scr="${k}" data-k="mg"><option value="8">24 dB</option><option value="9">27 dB</option><option value="10">30 dB（預設）</option>
              <option value="11">33 dB</option><option value="13">36 dB</option><option value="14">37.5 dB</option></select></div>` : ""}
          <div class="row sw"><div>外接 LED<div class="hint">WS2812，${pin}</div></div>
            <select data-scr="${k}" data-k="led"><option value="0">關閉</option><option value="10">暗</option><option value="25">中</option>
              <option value="50">亮</option><option value="100">最亮</option></select></div></div>`;
      }).join("") : `<div class="row"><div class="muted">插上螢幕後可以設定</div></div>`;
      const pk = document.getElementById("scrpick");
      if (pk) pk.onchange = (e) => { scrSel = e.target.value; renderScreenSettings(scr, BOARD); };
    }
    const pk = document.getElementById("scrpick");
    if (pk && document.activeElement !== pk) pk.value = scrSel;
    for (const b of box.querySelectorAll("[data-blk]")) b.style.display = b.dataset.blk === scrSel ? "" : "none";
    for (const x of scr) {
      const set = x.set || {};
      const mx = box.querySelector(`[data-micx="${CSS.escape(x.key)}"]`);
      if (mx) mx.style.display = x.micx && set.mic ? "" : "none";
      for (const el of box.querySelectorAll(`[data-scr="${CSS.escape(x.key)}"]`)) {
        if (document.activeElement === el) continue;
        let v = el.dataset.k === "rot" ? (set.arot && x.hw === "s3a175" ? "auto" : String(set.rot & 3))
          : el.dataset.k === "mic" ? (set.mic ? "1" : "0")
          : el.dataset.k === "mg" ? String(set.mg ?? 10)
          : String(el.dataset.k === "bri" ? set.bri || 160 : set.led || 0);
        if (el.tagName === "SELECT" && ![...el.options].some((o) => o.value === v)) el.add(new Option(v + "%", v));
        el.value = v;
      }
    }
  }

  // ---------------- 自訂動畫（AMOLED 主畫面 Clawd 的位置）----------------
  // 選單：原作者的 Clawd 或上傳過的影片；新增影片用系統的開啟檔案視窗，電腦用 ffmpeg 轉檔後傳到螢幕
  let animSig = "";
  function renderAnim(a, scr) {
    const box = document.getElementById("animbox");
    const list = a.list || [], sel = a.sel || "";
    const amoled = scr.filter((x) => x.hw === "s3a175");
    const prog = Object.entries(a.prog || {}).map(([, v]) => v);
    const cur = list.find((x) => x.id === sel);
    const sig = JSON.stringify([list.map((x) => x.id + x.name), sel, a.ffmpeg, a.job, prog, amoled.map((x) => x.key + x.av)]);
    if (sig === animSig) return;
    animSig = sig;
    let st = "";
    if (a.job) st = a.job.startsWith("轉檔中") ? `<div class="hint">${H(a.job)}</div>`
      : a.job === "找不到 ffmpeg" ? ""
      : `<div class="hint bad">${H(a.job)}，<a href="#" data-cmd="anim-clear" class="lk">知道了</a></div>`;
    for (const p of prog) st += `<div class="hint ${p.includes("失敗") ? "bad" : ""}">${H(p)}</div>`;
    if (!st && cur && amoled.some((x) => x.av === cur.crc)) st = `<div class="hint ok">已在螢幕上（主燈是 Claude 時顯示）</div>`;
    const need = !a.ffmpeg ? `<div class="hint" style="color:var(--yel)">新增影片要先安裝 ffmpeg：在 PowerShell 執行 <code>winget install Gyan.FFmpeg</code>，裝好再按一次「新增影片」</div>` : "";
    box.innerHTML = `<div class="row sw"><div>角色<div class="hint">1.75 吋 AMOLED 顯示 Claude 時使用</div></div>
        <select id="animsel"><option value="">Clawd（原作者）</option>${list.map((x) => `<option value="${H(x.id)}">${H(x.name)}</option>`).join("")}</select></div>
      ${cur ? `<div class="row"><img src="${H(cur.preview)}" width="140" height="114" style="border-radius:8px;background:var(--preview);image-rendering:pixelated">
        <div class="hint" style="margin-left:10px">${cur.n} 格，${(cur.n * cur.ms / 1000).toFixed(1)} 秒循環</div></div>` : ""}
      <div class="row"><div style="flex:1">${st}${need}<div class="hint">裁成 140 × 114，兩個上角會被圓弧遮住。最長 8 秒，每秒 15 格，循環播放。</div></div></div>
      <div class="btns" style="padding:4px 0 10px"><button data-cmd="anim-add">新增影片…</button>${cur ? `<button data-cmd="anim-del:${H(cur.id)}">刪除這個</button>` : ""}</div>`;
    const s = document.getElementById("animsel");
    s.value = sel;
    s.onchange = (e) => window.aimonCmd("anim-sel:" + e.target.value).then(render);
  }

  // ---------------- WiFi 分頁（只有 AMOLED）----------------
  // 每塊 AMOLED 一張卡片：WiFi 狀態、搜尋、掃描到的 WiFi（點了輸入密碼）、忘記 WiFi。
  // 設定過 WiFi、現在沒連線的螢幕也列出來（看得到連不上的原因）。SSID 是附近任何人都能取的名字，一律 H() 跳脫
  let wifiSig = "";
  function renderWifi(s, BOARD) {
    const conns = (s.screens || []).filter((x) => x.verified && x.hw === "s3a175");
    const confs = s.wifi || [];
    const keys = [...new Set([...conns.map((x) => x.key), ...confs.map((c) => c.key)])].sort();
    const now = Math.floor(Date.now() / 1000);
    const sigTxt = (r) => (r >= -60 ? "訊號強" : r >= -72 ? "訊號中" : "訊號弱");
    let h = "";
    for (const key of keys) {
      const x = conns.find((c) => c.key === key && !c.net) || conns.find((c) => c.key === key);
      const conf = confs.find((c) => c.key === key);
      const k = H(key), w = x && x.wifi;
      const where = x ? (x.net ? H(x.port) : `USB ${H(x.port)}`) : `<span class="muted">沒有連線</span>`;
      let st = "";
      if (w && w.st === 2) st = `<span class="ok">已連線</span> ${H(w.ssid)}<div class="hint">${H(w.ip)}，${sigTxt(w.rssi)}（${w.rssi} dBm）</div>`;
      else if (w && w.st === 1) st = `<span style="color:var(--yel)">連線中…</span> ${H(w.ssid)}`;
      else if (w && w.st === 3) st = `<span class="bad">連不上 ${H(w.ssid)}</span><div class="hint">密碼可能不對</div>`;
      else if (w && w.st === 4) st = `<span class="bad">找不到 ${H(w.ssid)}</span><div class="hint">只支援 2.4 GHz</div>`;
      else if (conf) st = `${H(conf.ssid)}${conf.err ? `<div class="hint bad">${H(conf.err)}</div>` : `<div class="hint">等待螢幕連線…</div>`}`;
      else st = `<span class="muted">未設定</span>`;
      const micOn = x && x.set && x.set.mic;
      if (x && x.net && micOn) st += `<div class="hint" style="color:var(--yel)">麥克風要插 USB 才能用</div>`;
      const oldFw = x && !x.wf;
      let body = "";
      if (oldFw) {
        body = `<div class="row"><div class="hint">韌體太舊，先到「狀態」更新</div></div>`;
      } else if (x) {
        const sc = x.scan;
        body = `<div class="row"><div class="btns">
            <button class="primary" data-cmd="wscan:${k}">${sc && sc.aps && sc.aps.length ? "重新搜尋" : "搜尋 WiFi"}</button>
            <button data-wman="${k}">手動輸入</button>
            ${conf || (w && w.st) ? `<button data-wforget="${k}">忘記 WiFi</button>` : ""}</div></div>`;
        if (sc && sc.running && now - sc.t < 20) body += `<div class="row"><div class="muted">搜尋中…</div></div>`;
        else if (sc && sc.running) body += `<div class="row"><div class="bad">螢幕沒有回應，請再搜尋一次</div></div>`;
        else if (sc && sc.err) body += `<div class="row"><div class="bad">搜尋失敗，請再試一次</div></div>`;
        else if (sc && !sc.aps.length) body += `<div class="row"><div class="muted">沒有找到 WiFi（只支援 2.4 GHz）</div></div>`;
        else if (sc) body += sc.aps.map((a) => {
          const cur = w && w.ssid === a.ssid && w.st === 2;
          const sec = a.sec === 2 ? "企業版（不支援）" : a.sec ? "需要密碼" : "開放";
          return `<div class="row wap" tabindex="0" role="button" data-wkey="${k}" data-ssid="${H(a.ssid)}" data-sec="${a.sec}">
            <div class="nm">${cur ? `<span class="ok">✓</span> ` : ""}${H(a.ssid)}</div><div class="sig">${sec}，${sigTxt(a.rssi)}</div></div>`;
        }).join("");
      } else {
        body = `<div class="row"><div class="hint">插 USB 才能修改</div>${conf ? `<button data-wforget="${k}" style="flex:none">忘記</button>` : ""}</div>`;
      }
      h += `<div class="card">
        <div class="row"><div class="k">螢幕</div><div class="v">1.75 吋 AMOLED（${where}）</div></div>
        <div class="row"><div class="k">WiFi</div><div class="v">${st}</div></div>${body}</div>`;
    }
    if (!keys.length) {
      const lcd = (s.screens || []).some((x) => x.verified && (x.hw || "c3") === "c3");
      h = `<div class="card"><div class="row"><div class="muted">${lcd ? "1.28 吋 LCD 沒有 WiFi。" : ""}插上 1.75 吋 AMOLED 後可以設定</div></div></div>`;
    }
    if (h !== wifiSig) { wifiSig = h; document.getElementById("wifibox").innerHTML = h; }
  }

  // 輸入 WiFi 密碼（manual = 連 WiFi 名稱也自己打，隱藏的 WiFi 用）。跟 ask() 一樣是頁面內的對話框，不會被每秒重畫蓋掉
  function wifiAsk(key, ssid, sec, manual) {
    const d = document.createElement("div");
    d.className = "ask";
    d.innerHTML = `<div class="box"><div class="msg"><b class="t"></b>
        <input class="txt" data-f="ssid" placeholder="WiFi 名稱" maxlength="32" spellcheck="false" autocomplete="off">
        <input class="txt" data-f="pass" type="password" placeholder="密碼" maxlength="64" spellcheck="false" autocomplete="off">
        <label class="hint" style="display:flex;align-items:center;gap:6px;margin-top:8px"><input type="checkbox" data-f="show">顯示密碼</label>
        <div class="hint bad" data-f="err"></div></div>
      <div class="btns"><button data-a="0">取消</button><button class="primary" data-a="1">連線</button></div></div>`;
    const f = (n) => d.querySelector(`[data-f="${n}"]`);
    d.querySelector(".t").textContent = manual ? "手動輸入 WiFi" : `連線到「${ssid}」`;
    f("ssid").value = ssid || "";
    if (!manual) f("ssid").style.display = "none";
    if (!manual && !sec) { f("pass").style.display = "none"; f("show").parentNode.style.display = "none"; }
    f("show").onchange = () => { f("pass").type = f("show").checked ? "text" : "password"; };
    const close = () => { d.remove(); document.removeEventListener("keydown", key2, true); };
    const go = async () => {
      const name = manual ? f("ssid").value.trim() : ssid;
      const r = await window.aimonCmd("wifi:" + JSON.stringify({ key, ssid: name, pass: f("pass").value }));
      if (String(r).startsWith("err:")) { f("err").textContent = String(r).slice(4); return; }
      close(); render();
    };
    const key2 = (e) => { if (e.key === "Escape") close(); else if (e.key === "Enter") { e.preventDefault(); go(); } };
    d.addEventListener("click", (e) => {
      e.stopPropagation();
      const a = e.target.closest("[data-a]");
      if (a) { if (a.dataset.a === "1") go(); else close(); }
      else if (e.target === d) close();
    });
    document.addEventListener("keydown", key2, true);
    document.body.appendChild(d);
    (manual ? f("ssid") : sec ? f("pass") : d.querySelector('[data-a="1"]')).focus();
  }

  document.addEventListener("click", async (e) => {
    const ap = e.target.closest(".wap");
    if (ap) {
      if (ap.dataset.sec === "2") { await ask("這是企業版 WiFi（要帳號密碼登入），螢幕不支援。請選別的 WiFi。", "知道了"); return; }
      wifiAsk(ap.dataset.wkey, ap.dataset.ssid, ap.dataset.sec !== "0", false);
      return;
    }
    const man = e.target.closest("[data-wman]");
    if (man) { wifiAsk(man.dataset.wman, "", true, true); return; }
    const fg = e.target.closest("[data-wforget]");
    if (fg && (await ask("要讓螢幕忘記 WiFi 嗎？之後要插著 USB 才會顯示。", "忘記"))) window.aimonCmd("wforget:" + fg.dataset.wforget).then(render);
  });

  // ---------------- 額度用量曲線（統計分頁）----------------
  // 一張線圖、一個 0-100% 的軸：短週期（5 小時；Gemini / ChatGPT 依各家標籤）實線、品牌色；長週期（本週）虛線、灰色。
  // 沒有 AIMonitor 在跑的空檔（兩點相隔超過 25 分鐘）斷開不連；額度重置提醒的門檻畫一條淡淡的參考線。滑鼠移上去看那個時間的數字
  let qAI = "claude", qDays = 1, qData = null, qT = 0, qStatus = null, qHover = null;
  function loadQHist(force) {
    if (!force && Date.now() - qT < 60000) return;
    qT = Date.now();
    const ai = qAI, days = qDays;
    window.aimonQuotaHist(ai, days).then((r) => {
      if (ai !== qAI || days !== qDays) return;
      try { qData = JSON.parse(r); } catch (_) { qData = null; }
      drawQ();
    });
  }
  function qLabels(ai) {
    const p = ((qStatus || {}).providers || {})[ai] || {};
    return ai === "claude" ? ["5 小時", "本週"] : [p.slabel || "5 小時", p.wlabel || "本週"];
  }
  function drawQ() {
    const seg = document.getElementById("qai");
    if (!seg.childElementCount) seg.innerHTML = ["claude", "chatgpt", "gemini"].map((ai) => `<button data-qai="${ai}" title="${NAMES[ai]}" aria-label="${NAMES[ai]}">${logo(ai)}</button>`).join("");
    for (const b of document.querySelectorAll("[data-qai]")) b.classList.toggle("on", b.dataset.qai === qAI);
    for (const b of document.querySelectorAll("[data-qd]")) b.classList.toggle("on", +b.dataset.qd === qDays);
    const [l5, lw] = qLabels(qAI), col = BRAND[qAI] || "var(--mut)", grey = col;   // 每週：同色調淡的虛線
    document.getElementById("qleg").innerHTML = `<span><i style="border-color:${col}"></i>${l5}</span><span><i style="border-color:${grey};border-top-style:dashed"></i>${lw}</span>`;
    const plot = document.getElementById("qplot");
    const sm = (qData && qData.samples) || [];
    if (!sm.length) { plot.innerHTML = `<div class="hint" style="padding:18px 0">還沒有資料（讀到額度後會開始記錄）</div>`; return; }
    const W = Math.max(260, plot.clientWidth || 420), H = 150, L = 38, R = 40, T = 8, B = 20;
    const t1 = qData.now, t0 = t1 - qDays * 86400;
    const x = (t) => L + ((t - t0) / (t1 - t0)) * (W - L - R), y = (v) => T + (1 - Math.min(100, v) / 100) * (H - T - B);
    const GAP = 25 * 60;
    const path = (k) => {
      let d = "", prev = null;
      for (const p of sm) {
        if (p[k] < 0) { prev = null; continue; }
        d += `${prev && p.t - prev.t <= GAP ? "L" : "M"}${x(p.t).toFixed(1)},${y(p[k]).toFixed(1)}`;
        prev = p;
      }
      return d;
    };
    let g = "";
    for (const v of [0, 50, 100]) g += `<line x1="${L}" x2="${W - R}" y1="${y(v)}" y2="${y(v)}" style="stroke:var(--grid)" stroke-width="1"/><text x="${L - 6}" y="${y(v) + 4}" text-anchor="end">${v}${v === 100 ? "%" : ""}</text>`;
    const red = (qStatus || {}).remindAt;
    if (red > 0 && red < 100) g += `<line x1="${L}" x2="${W - R}" y1="${y(red)}" y2="${y(red)}" style="stroke:var(--red)" stroke-opacity=".45" stroke-dasharray="3 3"/>`;
    // 時間刻度：24 小時每 6 小時一格，7 天每天午夜一格（本地時間）
    const step = qDays === 1 ? 6 * 3600 : 86400, tz = new Date().getTimezoneOffset() * 60;
    for (let t = Math.ceil((t0 - tz) / step) * step + tz; t <= t1; t += step) {
      if (t - t0 < 1800) continue;
      const d = new Date(t * 1000), lab = qDays === 1 ? `${String(d.getHours()).padStart(2, "0")}:00` : `${d.getMonth() + 1}/${d.getDate()}`;
      g += `<line x1="${x(t)}" x2="${x(t)}" y1="${T}" y2="${H - B}" style="stroke:var(--grid2)"/><text x="${x(t)}" y="${H - 5}" text-anchor="middle">${lab}</text>`;
    }
    g += `<path d="${path("w")}" fill="none" style="stroke:${grey}" stroke-opacity=".55" stroke-width="2" stroke-dasharray="5 4" stroke-linejoin="round" stroke-linecap="round"/>`;
    g += `<path d="${path("p")}" fill="none" style="stroke:${col}" stroke-width="2" stroke-linejoin="round" stroke-linecap="round"/>`;
    // 線尾直接標數字（兩個太近就錯開）
    const last = (k) => { for (let i = sm.length - 1; i >= 0; i--) if (sm[i][k] >= 0) return sm[i]; return null; };
    const a = last("p"), b = last("w");
    let ya = a ? y(a.p) + 4 : 0, yb = b ? y(b.w) + 4 : 0;
    if (a && b && Math.abs(ya - yb) < 12) { if (ya <= yb) { ya -= 6; yb += 6; } else { ya += 6; yb -= 6; } }
    if (a) g += `<text x="${x(a.t) + 6}" y="${ya}" style="fill:var(--fg)">${Math.round(a.p)}%</text>`;
    if (b) g += `<text x="${x(b.t) + 6}" y="${yb}">${Math.round(b.w)}%</text>`;
    g += `<g id="qx" style="display:none"><line y1="${T}" y2="${H - B}" style="stroke:var(--mut2)"/><circle r="4" style="fill:${col};stroke:var(--card)" stroke-width="2"/><circle r="4" style="fill:${grey};stroke:var(--card)" fill-opacity=".6" stroke-width="2"/></g>`;
    g += `<rect x="${L}" y="0" width="${W - L - R}" height="${H}" fill="transparent" id="qhit"/>`;
    plot.innerHTML = `<svg viewBox="0 0 ${W} ${H}" height="${H}">${g}</svg><div class="qtip" style="display:none"></div>`;
    const hit = plot.querySelector("#qhit"), cross = plot.querySelector("#qx"), tip = plot.querySelector(".qtip");
    const show = (ev) => {
      const r = plot.querySelector("svg").getBoundingClientRect(), mx = ((ev.clientX - r.left) / r.width) * W;
      let best = sm[0];
      for (const p of sm) if (Math.abs(x(p.t) - mx) < Math.abs(x(best.t) - mx)) best = p;
      const px = x(best.t), [c1, c2] = cross.querySelectorAll("circle");
      cross.style.display = "";
      cross.querySelector("line").setAttribute("x1", px); cross.querySelector("line").setAttribute("x2", px);
      c1.style.display = best.p >= 0 ? "" : "none"; c1.setAttribute("cx", px); c1.setAttribute("cy", y(Math.max(0, best.p)));
      c2.style.display = best.w >= 0 ? "" : "none"; c2.setAttribute("cx", px); c2.setAttribute("cy", y(Math.max(0, best.w)));
      const d = new Date(best.t * 1000), hm = `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
      tip.innerHTML = `<div class="muted">${qDays === 1 ? hm : `${d.getMonth() + 1}/${d.getDate()} ${hm}`}</div>` +
        (best.p >= 0 ? `<div>${l5} <b>${Math.round(best.p)}%</b></div>` : "") + (best.w >= 0 ? `<div>${lw} <b>${Math.round(best.w)}%</b></div>` : "");
      tip.style.display = "";
      const left = (px / W) * r.width;
      tip.style.left = Math.min(r.width - tip.offsetWidth, Math.max(0, left + (left > r.width / 2 ? -tip.offsetWidth - 10 : 10))) + "px";
    };
    hit.addEventListener("mousemove", show);
    hit.addEventListener("mouseleave", () => { cross.style.display = "none"; tip.style.display = "none"; });
  }
  document.addEventListener("click", (e) => {
    const a = e.target.closest("[data-qai]"), d = e.target.closest("[data-qd]");
    if (a) { qAI = a.dataset.qai; qData = null; drawQ(); loadQHist(true); }
    if (d) { qDays = +d.dataset.qd; qData = null; drawQ(); loadQHist(true); }
  });
  window.addEventListener("resize", () => { if (qData) drawQ(); });

  const BRAND = { claude: "var(--claude)", chatgpt: "var(--gpt)", gemini: "var(--gemini)" };   // ChatGPT：深色主題淺灰、淺色主題黑色
  function fmtDur(sec) {
    sec = Math.round(sec || 0);
    if (sec < 60) return sec + " 秒";
    if (sec < 3600) return Math.round(sec / 60) + " 分";
    return Math.floor(sec / 3600) + " 小時 " + Math.floor((sec % 3600) / 60) + " 分";
  }
  // 本週 Claude 用量來源（claude.ai 用量回應的 seven_day_breakdown）；沒有資料整張卡片不顯示
  const USRC = { claude_code: "Claude Code", chat: "聊天", cowork: "Cowork", other: "其他" };
  let lastSrc = "";
  function renderSources(s) {
    const src = s.usageSources || [], pw = s.quota ? s.quota.pw : -1;
    const key = JSON.stringify([src, pw]);
    if (key === lastSrc) return;
    lastSrc = key;
    const el = document.getElementById("usrc");
    el.style.display = src.length ? "" : "none";
    el.innerHTML = `<h2>Claude 本週用在哪裡</h2>`
      + src.map((x) => `<div class="srow src" title="佔本週已用量 ${Math.round(x.pct)}%"><div class="nm">${USRC[x.key] || H(x.name || x.key)}</div><div class="bar"><i style="width:${Math.max(1, x.limit)}%;background:${BRAND.claude}"></i></div><div class="val">${Math.round(x.limit)}%</div></div>`).join("")
      + `<div style="height:6px"></div>`;
  }
  let lastStats = "";
  function renderStats(s) {
    const key = JSON.stringify([s.today, s.week]);
    if (key === lastStats) return;
    lastStats = key;
    const today = s.today || [];
    let h = `<h2>今日</h2>`;
    if (!today.length) {
      h += `<div class="hint" style="padding:4px 0 12px">今天還沒有偵測到生成。</div>`;
    } else {
      const max = Math.max(1, ...today.map((t) => t[2]));
      let tc = 0, ts = 0;
      for (const [ai, c, sec] of today) {
        tc += c; ts += sec;
        h += `<div class="srow"><div class="nm" title="${NAMES[ai] || H(ai)}" aria-label="${NAMES[ai] || H(ai)}">${LOGOS[ai] ? logo(ai) : H(NAMES[ai] || ai)}</div><div class="bar"><i style="width:${Math.max(3, (sec / max) * 100)}%;background:${BRAND[ai] || "var(--mut)"}"></i></div><div class="val"><span>${c} 次</span><span>${fmtDur(sec)}</span></div></div>`;
      }
      h += `<div class="srow sum"><div class="nm"></div><div class="bar"></div><div class="val"><span>${tc} 次</span><span>${fmtDur(ts)}</span></div></div>`;
    }
    const week = s.week || [];
    if (week.some((d) => d.secs)) {
      const tot = (d) => Object.values(d.secs || {}).reduce((a, b) => a + b, 0);
      const wmax = Math.max(1, ...week.map(tot));
      const WD = "日一二三四五六";
      const leg = ["claude", "chatgpt", "gemini"].map((ai) => `<span><i style="background:${BRAND[ai]}"></i>${NAMES[ai]}</span>`).join("");
      const short = (sec) => (sec >= 3600 ? `${Math.floor(sec / 3600)}h ${Math.floor((sec % 3600) / 60)}m` : sec >= 60 ? `${Math.round(sec / 60)}m` : sec ? `${sec}s` : "");
      h += `<div class="whead"><h2>最近 7 天生成時間</h2><span class="leg">${leg}</span></div><div class="week" id="week"><div class="base"></div><div class="wtip" id="wtip"></div>` + week.map((d, i) => {
        const segs = ["gemini", "chatgpt", "claude"].map((ai) => {
          const v = (d.secs || {})[ai] || 0;
          return v ? `<div style="height:${Math.max(2, (v / wmax) * 96)}px;background:${BRAND[ai]}"></div>` : "";
        }).join("");
        return `<div class="col${i === week.length - 1 ? " today" : ""}" data-i="${i}"><div class="val">${short(tot(d))}</div><div class="stack">${segs}</div><div class="lbl">${i === week.length - 1 ? "今天" : WD[d.wd]}</div></div>`;
      }).join("") + `</div><div style="height:10px"></div>`;
    }
    document.getElementById("stats").innerHTML = h;
    // 滑鼠指著哪一天：跳出那天三家各多久、幾次（放在長條旁邊；右半邊的天放在左側，免得超出卡片）
    const wk = document.getElementById("week"), tip = document.getElementById("wtip");
    if (wk && tip) wk.querySelectorAll(".col").forEach((c) => {
      c.onmouseenter = () => {
        const d = week[+c.dataset.i] || {}, secs = d.secs || {}, cnt = d.count || {};
        const all = Object.values(secs).reduce((a, b) => a + b, 0), allC = Object.values(cnt).reduce((a, b) => a + b, 0);
        if (!all) { tip.style.display = "none"; return; }
        const [mm, dd] = (d.day || "").split("/").map(Number);
        let t = `<div class="d">${mm}/${dd}（${"日一二三四五六"[d.wd]}），${fmtDur(all)}，${allC} 次</div>`;
        for (const ai of ["claude", "chatgpt", "gemini"]) if (secs[ai]) t += `<div class="r"><span><i style="background:${BRAND[ai]}"></i>${NAMES[ai]}</span><span>${fmtDur(secs[ai])}，${cnt[ai] || 0} 次</span></div>`;
        tip.innerHTML = t;
        tip.style.display = "block";
        const cr = c.getBoundingClientRect(), wr = wk.getBoundingClientRect();
        const right = cr.left + cr.width / 2 - wr.left > wr.width / 2;
        tip.style.left = right ? "" : (cr.right - wr.left + 4) + "px";
        tip.style.right = right ? (wr.right - cr.left + 4) + "px" : "";
      };
      c.onmouseleave = () => { tip.style.display = "none"; };
    });
  }

  function start() {
    // Cloudflare 驗證頁之類的非 JSON 內容：先讓它跑完（完成後會自動重新載入）
    const txt = (document.body && document.body.innerText) || "";
    if (!/^\s*[\[{]/.test(txt)) return;
    build(); render(); setInterval(render, 1000);
  }
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", start);
  else start();
})();
