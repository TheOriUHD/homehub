// Liquid glass: real refraction for the app's glass panels, drawn in one pass.
//
// Everything behind a panel is one still picture, and panels only slide over it.
// So the picture stays a plain CSS background that never repaints, and a single
// WebGL canvas above it draws only what sits behind each panel, sampled from a
// copy of that picture. That costs one short GPU pass per moved frame and nothing
// when idle. The panels themselves are plain translucent elements with no
// backdrop filter, which is what keeps scrolling smooth: a backdrop filter
// re-renders per panel, per frame, however little has changed.
//
// The panes are Glisse's (see ui/card.tsx). Glisse would refract each one with
// a live SVG backdrop filter, which in Chromium re-renders every pane on every
// frame and brought scrolling down to a few frames a second. Its panes keep
// everything else Glisse gives them; only the bend comes from here. Glisse's
// small controls (switch, slider, tab bar) and its dialogs keep their own, as
// there are only ever a few. Without WebGL, panes keep Glisse's frost.

import dusk from "../pages/landing/dusk.webp?url";

const PANELS = ".lg-glass:not(.lg-button, .lg-input, .hh-dialog)";
/** Glisse's controls and dialogs bend their own backdrop, so nothing inside them is a pane here. */
const OWN_LENS = ".lg-switch, .lg-slider, .lg-tab-bar, .lg-segmented, .lg-menu, .hh-dialog, .bg-overlay";

const MIN_SIDE = 28;

/** Glass index of refraction. */
const IOR = 1.5;
/**
 * The bend is a band along the edge. A share of the short side keeps it well
 * clear of the middle: much wider and the band closes into a visible round lens
 * inside every box. STRENGTH is the shift at the very rim, in bezels.
 */
const BEZEL_SHARE = 0.3;
const MIN_BEZEL = 10;
const MAX_BEZEL = 44;
const STRENGTH = 1.25;
const DISPERSION = 0.04;
const SATURATION = 1.5;
/** How soft the picture is behind glass, in CSS pixels. */
const PANEL_BLUR = 2;
/**
 * The canvas renders one pixel per CSS pixel, a quarter of a Retina screen's.
 * What it draws is blurred anyway, and its edge sits under the panel's rim, so
 * the extra pixels would cost a lot and show nothing.
 */
const RENDER_SCALE = 1;
/** Keeps drawing this long after a transition starts, for the panel's spring. */
const SETTLE_MS = 450;

/** Snell's law for a slab, over a domed edge. t runs from rim (0) to band end (1). */
function refraction(t: number): number {
  const u = 1 - Math.max(t, 0.002);
  const incident = Math.atan(u / Math.sqrt(1 - u * u));
  return Math.tan(incident - Math.asin(Math.sin(incident) / IOR));
}
const PEAK = refraction(0);

/** The band's shape for a panel. grow keeps the corners crease-free: see the shader. */
function bandOf(width: number, height: number, radius: number) {
  const bezel = Math.max(MIN_BEZEL, Math.min(MAX_BEZEL, Math.min(width, height) * BEZEL_SHARE));
  const short = Math.min(width, height) / 2;
  const grow = Math.max(-1, Math.min(1, (short - radius) / bezel - 1));
  return { bezel, grow, reach: 1 + grow, shift: bezel * STRENGTH };
}

function radiusOf(el: HTMLElement, width: number, height: number): number {
  const raw = Number.parseFloat(getComputedStyle(el).borderTopLeftRadius) || 0;
  return Math.round(Math.min(raw, width / 2, height / 2));
}

const VERTEX = `
attribute vec2 corner;
uniform vec4 box;
uniform vec2 view;
varying vec2 at;
void main() {
  at = box.xy + corner * box.zw;
  gl_Position = vec4(at / view * vec2(2.0, -2.0) + vec2(-1.0, 1.0), 0.0, 1.0);
}`;

// Depth inside a panel is measured on inset copies of its outline. Each copy's
// corner radius starts at the panel's own, so the rim matches it exactly, and
// changes by grow per pixel of depth, so the deepest copies meet at the middle
// of the short side without a crease. Finding the copy through a corner point
// is a quadratic in depth.
const PANEL = `
precision highp float;
uniform sampler2D soft;
uniform vec2 view;
uniform vec4 rect;
uniform float radius, bezel, shift, grow, reach, dpr, peak, ior, spread, saturation;
varying vec2 at;

float bend(float t) {
  float u = 1.0 - max(t, 0.002);
  float incident = atan(u / sqrt(1.0 - u * u));
  return tan(incident - asin(sin(incident) / ior)) / peak;
}

float cornerDepth(float ex, float ey) {
  float a = radius - ex;
  float b = radius - ey;
  float c = a * a + b * b - radius * radius;
  if (c > 0.0) return ex < radius && ey < radius ? 0.0 : -1.0;
  float qa = 2.0 * reach * reach - grow * grow;
  float qb = 2.0 * reach * (a + b) - 2.0 * radius * grow;
  if (abs(qa) < 0.000001) return qb == 0.0 ? -1.0 : -c / qb;
  float disc = qb * qb - 4.0 * qa * c;
  if (disc < 0.0) return -1.0;
  float root = sqrt(disc);
  float first = (-qb - root) / (2.0 * qa);
  float second = (-qb + root) / (2.0 * qa);
  float low = min(first, second);
  return low >= 0.0 ? low : max(first, second);
}

void main() {
  vec2 half_ = rect.zw * 0.5;
  vec2 d = at - rect.xy - half_;
  vec2 q = abs(d) - (half_ - radius);
  float outline = length(max(q, 0.0)) + min(max(q.x, q.y), 0.0) - radius;
  float mask = clamp(0.5 - outline * dpr, 0.0, 1.0);
  if (mask <= 0.0) discard;
  float ex = half_.x - abs(d.x);
  float ey = half_.y - abs(d.y);
  float depth = min(ex, ey);
  vec2 outward = ex < ey ? vec2(1.0, 0.0) : vec2(0.0, 1.0);
  float corner = cornerDepth(ex, ey);
  if (corner >= 0.0) {
    float centre = radius + reach * corner;
    if (ex < centre && ey < centre) {
      vec2 toward = vec2(centre - ex, centre - ey);
      float len = length(toward);
      depth = corner;
      if (len > 0.0) outward = toward / len;
    }
  }
  vec2 offset = vec2(0.0);
  if (depth < bezel) offset = -sign(d) * outward * bend(depth / bezel) * shift;
  vec3 colour = vec3(
    texture2D(soft, (at + offset * (1.0 + spread)) / view).r,
    texture2D(soft, (at + offset) / view).g,
    texture2D(soft, (at + offset * (1.0 - spread)) / view).b
  );
  float luma = dot(colour, vec3(0.2126, 0.7152, 0.0722));
  colour = mix(vec3(luma), colour, saturation);
  gl_FragColor = vec4(colour * mask, mask);
}`;

function program(gl: WebGLRenderingContext, fragment: string): WebGLProgram {
  const made = gl.createProgram()!;
  for (const [type, source] of [
    [gl.VERTEX_SHADER, VERTEX],
    [gl.FRAGMENT_SHADER, fragment],
  ] as const) {
    const shader = gl.createShader(type)!;
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    gl.attachShader(made, shader);
  }
  gl.bindAttribLocation(made, 0, "corner");
  gl.linkProgram(made);
  if (!gl.getProgramParameter(made, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(made) ?? "shader failed");
  return made;
}

function uniforms(gl: WebGLRenderingContext, target: WebGLProgram, names: string[]) {
  return Object.fromEntries(names.map((name) => [name, gl.getUniformLocation(target, name)]));
}

/**
 * The picture behind the page: the wallpaper from the data dir, or the painted
 * dusk view built into the bundle. `down` is its CSS background position, so
 * the bend samples exactly what CSS shows.
 */
type Scene = { image: HTMLImageElement; down: number };

/** The same picture CSS paints behind the page, so the two line up exactly. */
function paintScene(ctx: CanvasRenderingContext2D, { image, down }: Scene, w: number, h: number, landing: boolean) {
  // Same as CSS: cover, centred, `down` of the way down.
  const scale = Math.max(w / image.naturalWidth, h / image.naturalHeight);
  const iw = image.naturalWidth * scale;
  const ih = image.naturalHeight * scale;
  ctx.drawImage(image, (w - iw) / 2, (h - ih) * down, iw, ih);
  const shade = ctx.createLinearGradient(0, 0, 0, h);
  if (landing) {
    shade.addColorStop(0.35, "rgb(12 10 20 / 10%)");
    shade.addColorStop(0.9, "rgb(12 10 20 / 62%)");
  } else {
    shade.addColorStop(0, "rgb(12 10 20 / 4%)");
    shade.addColorStop(1, "rgb(12 10 20 / 42%)");
  }
  ctx.fillStyle = shade;
  ctx.fillRect(0, 0, w, h);
}

type Panel = {
  el: HTMLElement;
  radius: number;
  bezel: number;
  grow: number;
  reach: number;
  shift: number;
  /** The nearest ancestor that clips it, so a band never shows past a scroller's edge. */
  clip: HTMLElement | null;
};

function clipOf(el: HTMLElement): HTMLElement | null {
  for (let at = el.parentElement; at && at !== document.body; at = at.parentElement) {
    const style = getComputedStyle(at);
    if (style.overflowX !== "visible" || style.overflowY !== "visible") return at;
  }
  return null;
}

function startRenderer(scene: Scene): boolean {
  const canvas = document.createElement("canvas");
  canvas.setAttribute("aria-hidden", "true");
  canvas.id = "liquid-glass";
  const gl = canvas.getContext("webgl", { alpha: true, antialias: false, depth: false, stencil: false, powerPreference: "low-power" });
  if (!gl) return false;

  const glass = program(gl, PANEL);
  const at = uniforms(gl, glass, [
    "box", "view", "soft", "rect", "radius", "bezel", "shift", "grow", "reach", "dpr", "peak", "ior", "spread", "saturation",
  ]);
  const quad = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, quad);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([0, 0, 1, 0, 0, 1, 1, 1]), gl.STATIC_DRAW);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);

  gl.bindTexture(gl.TEXTURE_2D, gl.createTexture());
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
  gl.useProgram(glass);
  gl.clearColor(0, 0, 0, 0);

  let width = 0;
  let height = 0;
  let scale = 1;
  let landing: boolean | null = null;

  /** Paints the soft copy of the picture. Runs on resize and page change only. */
  const bake = () => {
    width = window.innerWidth;
    height = window.innerHeight;
    scale = Math.min(window.devicePixelRatio || 1, RENDER_SCALE);
    const w = Math.round(width * scale);
    const h = Math.round(height * scale);
    landing = !!document.querySelector(".glass-scene");
    canvas.width = w;
    canvas.height = h;
    const sharp = document.createElement("canvas");
    sharp.width = w;
    sharp.height = h;
    paintScene(sharp.getContext("2d")!, scene, w, h, landing);
    const soft = document.createElement("canvas");
    soft.width = w;
    soft.height = h;
    const ctx = soft.getContext("2d")!;
    ctx.drawImage(sharp, 0, 0);
    if (typeof ctx.filter === "string") {
      ctx.filter = `blur(${PANEL_BLUR * scale}px)`;
      ctx.drawImage(sharp, 0, 0);
    } else {
      // Safari's canvas has no filter. Down and back up is close enough here.
      const small = document.createElement("canvas");
      small.width = Math.ceil(w / (PANEL_BLUR * scale * 2));
      small.height = Math.ceil(h / (PANEL_BLUR * scale * 2));
      small.getContext("2d")!.drawImage(sharp, 0, 0, small.width, small.height);
      (ctx as CanvasRenderingContext2D).imageSmoothingQuality = "high";
      (ctx as CanvasRenderingContext2D).drawImage(small, 0, 0, w, h);
    }
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGB, gl.RGB, gl.UNSIGNED_BYTE, soft);
    gl.viewport(0, 0, w, h);
    gl.uniform2f(at.view, width, height);
    gl.uniform1i(at.soft, 0);
    gl.uniform1f(at.dpr, scale);
    gl.uniform1f(at.peak, PEAK);
    gl.uniform1f(at.ior, IOR);
    gl.uniform1f(at.spread, DISPERSION);
    gl.uniform1f(at.saturation, SATURATION);
  };

  const panels = new Map<HTMLElement, Panel>();

  const measure = (panel: Panel) => {
    const { offsetWidth: w, offsetHeight: h } = panel.el;
    panel.radius = radiusOf(panel.el, w, h);
    Object.assign(panel, bandOf(w, h, panel.radius));
    panel.clip = clipOf(panel.el);
  };

  const draw = () => {
    gl.clear(gl.COLOR_BUFFER_BIT);
    const clips = new Map<HTMLElement, DOMRect>();
    for (const panel of panels.values()) {
      const r = panel.el.getBoundingClientRect();
      if (r.width < MIN_SIDE || r.height < MIN_SIDE) continue;
      let left = Math.max(r.left, 0);
      let top = Math.max(r.top, 0);
      let right = Math.min(r.right, width);
      let bottom = Math.min(r.bottom, height);
      if (panel.clip) {
        let c = clips.get(panel.clip);
        if (!c) {
          c = panel.clip.getBoundingClientRect();
          clips.set(panel.clip, c);
        }
        left = Math.max(left, c.left);
        top = Math.max(top, c.top);
        right = Math.min(right, c.right);
        bottom = Math.min(bottom, c.bottom);
      }
      if (right <= left || bottom <= top) continue;
      gl.uniform4f(at.box, left, top, right - left, bottom - top);
      gl.uniform4f(at.rect, r.left, r.top, r.width, r.height);
      gl.uniform1f(at.radius, panel.radius);
      gl.uniform1f(at.bezel, panel.bezel);
      gl.uniform1f(at.shift, panel.shift);
      gl.uniform1f(at.grow, panel.grow);
      gl.uniform1f(at.reach, panel.reach);
      gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
    }
  };

  // One frame per change, and none at all while nothing moves.
  let frame = 0;
  let settleUntil = 0;
  const tick = (now: number) => {
    frame = 0;
    draw();
    if (now < settleUntil) frame = requestAnimationFrame(tick);
  };
  const redraw = () => {
    if (!frame) frame = requestAnimationFrame(tick);
  };
  const settle = () => {
    settleUntil = performance.now() + SETTLE_MS;
    redraw();
  };

  const sizes = new ResizeObserver((entries) => {
    for (const entry of entries) {
      const panel = panels.get(entry.target as HTMLElement);
      if (panel) measure(panel);
    }
    redraw();
  });

  const scan = () => {
    if (!!document.querySelector(".glass-scene") !== landing) bake();
    for (const panel of panels.values()) {
      if (!panel.el.isConnected) {
        sizes.unobserve(panel.el);
        panels.delete(panel.el);
      }
    }
    for (const el of document.querySelectorAll<HTMLElement>(PANELS)) {
      // Glass inside glass has nothing left to refract, and anything inside a
      // dialog or control floats over something other than the picture.
      if (panels.has(el) || el.parentElement?.closest(`${PANELS}, ${OWN_LENS}`)) continue;
      const panel: Panel = { el, radius: 0, bezel: 0, grow: 0, reach: 0, shift: 0, clip: null };
      measure(panel);
      panels.set(el, panel);
      el.setAttribute("data-lens", "");
      sizes.observe(el);
    }
    redraw();
  };

  bake();
  document.body.prepend(canvas);
  document.documentElement.classList.add("liquid-glass");

  let queued = 0;
  new MutationObserver(() => {
    if (queued) return;
    queued = requestAnimationFrame(() => {
      queued = 0;
      scan();
    });
  }).observe(document.body, { childList: true, subtree: true });
  document.addEventListener("scroll", redraw, { capture: true, passive: true });
  // Only something that moves a panel needs drawing: a colour fade on a link is
  // no reason to wake the GPU.
  document.addEventListener(
    "transitionrun",
    (e) => {
      if (e.propertyName === "transform" && (e.target as Element).closest?.("[data-lens]")) settle();
    },
    { passive: true },
  );
  document.addEventListener(
    "animationstart",
    (e) => {
      if ((e.target as Element).closest?.("[data-lens]")) settle();
    },
    { passive: true },
  );

  let resized = 0;
  window.addEventListener("resize", () => {
    clearTimeout(resized);
    resized = window.setTimeout(() => {
      bake();
      panels.forEach(measure);
      redraw();
    }, 120);
  });
  canvas.addEventListener("webglcontextlost", () => document.documentElement.classList.remove("liquid-glass"));
  scan();
  return true;
}

export function startLiquidGlass() {
  if (matchMedia("(prefers-reduced-transparency: reduce)").matches) return;
  const start = (scene: Scene) => {
    try {
      startRenderer(scene);
    } catch (err) {
      // The page keeps its CSS scene and blur, so nothing is lost but the bend.
      console.warn("liquid glass unavailable", err);
    }
  };
  const load = (src: string, down: number, otherwise?: () => void) => {
    const image = new Image();
    image.onload = () => start({ image, down });
    if (otherwise) image.onerror = otherwise;
    image.src = src;
  };
  // A 404 means no wallpaper was set, and the page shows the dusk view.
  load("/wallpaper", 0.6, () => load(dusk, 0.62));
}
