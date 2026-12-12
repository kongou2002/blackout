// Injected into every page of the recording: caption, fake cursor, click ring, highlight. Recording only.
// Coordinates are CSS pixels of the 1440x900 viewport (captured 1:1).
(() => {
  if (window.__ov) return;
  const css = `
  #ov-root{position:fixed;inset:0;pointer-events:none;z-index:2147483647;font-family:-apple-system,BlinkMacSystemFont,'Helvetica Neue',Arial,sans-serif}
  #ov-cap{position:absolute;left:50%;bottom:40px;transform:translate(-50%,6px);max-width:1100px;width:max-content;box-sizing:border-box;padding:11px 22px;background:rgba(10,11,13,.92);border:1px solid rgba(70,72,84,.85);border-radius:9px;color:#f5f2ea;font:500 25px/34px -apple-system,BlinkMacSystemFont,'Helvetica Neue',Arial,sans-serif;text-align:center;opacity:0;transition:opacity .3s ease,transform .3s ease,left .4s ease,bottom .4s ease;box-shadow:0 6px 24px rgba(0,0,0,.35)}
  #ov-cap.on{opacity:1;transform:translate(-50%,0)}
  #ov-cap b{color:#f4b942;font-weight:650}
  #ov-cur{position:absolute;left:0;top:0;width:23px;height:23px;transition:transform .9s cubic-bezier(.45,.05,.25,1);transform:translate(720px,660px);filter:drop-shadow(0 2px 3px rgba(0,0,0,.6));opacity:0}
  #ov-ring{position:absolute;width:42px;height:42px;margin:-21px 0 0 -21px;border:3px solid #f4b942;border-radius:50%;opacity:0}
  #ov-ring.go{animation:ovring .5s ease-out}
  @keyframes ovring{0%{opacity:.9;transform:scale(.3)}100%{opacity:0;transform:scale(1.4)}}
  #ov-hl{position:absolute;border:3px solid #f4b942;border-radius:6px;box-shadow:0 0 0 4000px rgba(10,11,13,.38);opacity:0;transition:all .45s ease}
  #ov-hl.on{opacity:1}
  #ov-root[popover]{inset:0;width:100%;height:100%;max-width:none;max-height:none;margin:0;padding:0;border:0;background:transparent;overflow:visible;color:inherit}
  `;
  const mount = () => {
    if (document.getElementById("ov-root")) return;
    const st = document.createElement("style");
    st.textContent = css;
    document.head.appendChild(st);
    const r = document.createElement("div");
    r.id = "ov-root";
    r.innerHTML = `<div id="ov-hl"></div><div id="ov-cap"></div><div id="ov-ring"></div>
      <svg id="ov-cur" viewBox="0 0 24 24"><path d="M4 2l15 11-6.5 1.2L9 21z" fill="#f5f2ea" stroke="#0A0B0D" stroke-width="1.4" stroke-linejoin="round"/></svg>`;
    document.body.appendChild(r);
  };
  const $ = (id) => document.getElementById(id);
  const state = { cx: 720, cy: 660 };
  window.__ov = {
    mount,
    caption(html) {
      mount();
      const c = $("ov-cap");
      if (!html) return c.classList.remove("on");
      c.classList.remove("on");
      setTimeout(() => {
        c.innerHTML = html;
        c.classList.add("on");
      }, 180);
    },
    /** place the caption: x = horizontal centre, bottom = distance from the bottom edge, w = max width (CSS px) */
    capPos(p) {
      mount();
      const c = $("ov-cap");
      c.style.left = (p?.x ?? 720) + "px";
      c.style.bottom = (p?.bottom ?? 40) + "px";
      c.style.maxWidth = (p?.w ?? 1100) + "px";
    },
    cursor(x, y, ms = 900) {
      mount();
      const c = $("ov-cur");
      c.style.transitionDuration = ms + "ms";
      c.style.transform = `translate(${x}px,${y}px)`;
      state.cx = x;
      state.cy = y;
    },
    hideCursor(h) {
      mount();
      $("ov-cur").style.opacity = h ? "0" : "1";
    },
    click() {
      const g = $("ov-ring");
      g.style.left = state.cx + 3 + "px";
      g.style.top = state.cy + 3 + "px";
      g.classList.remove("go");
      void g.offsetWidth;
      g.classList.add("go");
    },
    highlight(rect) {
      mount();
      const h = $("ov-hl");
      if (!rect) return h.classList.remove("on");
      Object.assign(h.style, { left: rect.x - 5 + "px", top: rect.y - 5 + "px", width: rect.w + 10 + "px", height: rect.h + 10 + "px" });
      h.classList.add("on");
    },
    /** re-enter the top layer so the overlay sits above an open modal <dialog> and its backdrop */
    top() {
      mount();
      const r = $("ov-root");
      if (!r.hasAttribute("popover")) r.setAttribute("popover", "manual");
      if (r.matches(":popover-open")) r.hidePopover();
      r.showPopover();
    },
    restore(s) {
      mount();
      this.capPos(s.capPos);
      if (s.caption) this.caption(s.caption);
      if (s.cursor) this.cursor(s.cursor[0], s.cursor[1], 0);
      this.hideCursor(!!s.hidden);
    },
  };
  if (document.readyState !== "loading") mount();
  else document.addEventListener("DOMContentLoaded", mount);
})();
