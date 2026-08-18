var __defProp = Object.defineProperty;
var __defNormalProp = (obj, key, value) => key in obj ? __defProp(obj, key, { enumerable: true, configurable: true, writable: true, value }) : obj[key] = value;
var __publicField = (obj, key, value) => __defNormalProp(obj, typeof key !== "symbol" ? key + "" : key, value);
class Canvas2DRenderer {
  constructor(canvas) {
    __publicField(this, "kind", "canvas2d");
    __publicField(this, "context");
    __publicField(this, "dpr", 1);
    __publicField(this, "destroyed", false);
    this.canvas = canvas;
    this.context = canvas.getContext("2d");
  }
  /** A 2D context can fail to allocate when too many canvases are live. */
  get available() {
    return this.context !== null;
  }
  get lost() {
    return this.destroyed || this.context === null;
  }
  resize(width, height, dpr) {
    this.dpr = dpr;
    this.canvas.width = Math.max(1, Math.round(width * dpr));
    this.canvas.height = Math.max(1, Math.round(height * dpr));
  }
  draw(scene) {
    const context = this.context;
    if (!context || this.destroyed) return;
    context.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);
    context.clearRect(0, 0, scene.width, scene.height);
    if (scene.background) {
      context.fillStyle = css(scene.background);
      context.fillRect(0, 0, scene.width, scene.height);
    }
    for (const quad of scene.quads) {
      context.fillStyle = css(quad.color);
      context.fillRect(quad.x, quad.y, quad.width, quad.height);
    }
  }
  destroy() {
    this.destroyed = true;
    this.context = null;
  }
}
function css(color) {
  const byte = (component) => Math.max(0, Math.min(255, Math.round(component * 255)));
  return `rgba(${byte(color[0])}, ${byte(color[1])}, ${byte(color[2])}, ${color[3]})`;
}
const meterShader = "// One instanced draw call for every rectangle in a scene.\n//\n// The unit quad is generated from the vertex index rather than read from a\n// buffer: six vertices of constant geometry are cheaper to compute than to\n// fetch, and it removes a buffer that would have to be created, bound and kept\n// alive for no reason.\n//\n// Per-instance data is the rectangle and its colour, so a scene of N quads is\n// one draw with N instances. That is the whole reason this path exists — the\n// arrangement canvas and the spectrogram are thousands of rectangles per frame,\n// and Canvas2D pays a call per rectangle.\n\nstruct Uniforms {\n  // Logical size in CSS pixels. Rectangles arrive in the same space, so the\n  // shader converts once here rather than the CPU converting every quad.\n  viewport: vec2f,\n};\n\n@group(0) @binding(0) var<uniform> uniforms: Uniforms;\n\nstruct VertexOutput {\n  @builtin(position) position: vec4f,\n  @location(0) color: vec4f,\n};\n\n@vertex\nfn vertexMain(\n  @builtin(vertex_index) vertexIndex: u32,\n  @location(0) rect: vec4f,\n  @location(1) color: vec4f,\n) -> VertexOutput {\n  // Two triangles, counter-clockwise, covering the unit square.\n  var corners = array<vec2f, 6>(\n    vec2f(0.0, 0.0), vec2f(1.0, 0.0), vec2f(0.0, 1.0),\n    vec2f(0.0, 1.0), vec2f(1.0, 0.0), vec2f(1.0, 1.0),\n  );\n\n  let corner = corners[vertexIndex];\n  let pixel = rect.xy + corner * rect.zw;\n\n  // CSS pixels (origin top-left, y down) to clip space (origin centre, y up).\n  let ndc = vec2f(\n    pixel.x / uniforms.viewport.x * 2.0 - 1.0,\n    1.0 - pixel.y / uniforms.viewport.y * 2.0,\n  );\n\n  var out: VertexOutput;\n  out.position = vec4f(ndc, 0.0, 1.0);\n  out.color = color;\n  return out;\n}\n\n@fragment\nfn fragmentMain(in: VertexOutput) -> @location(0) vec4f {\n  // Straight alpha in, premultiplied out: the context is configured for\n  // premultiplied alpha, and handing it straight alpha darkens every edge.\n  return vec4f(in.color.rgb * in.color.a, in.color.a);\n}\n";
const FLOATS_PER_QUAD = 8;
const INITIAL_CAPACITY = 256;
async function createWebGPURenderer(options) {
  const gpu = options.gpu ?? navigator.gpu;
  if (!gpu) return null;
  try {
    const adapter = await gpu.requestAdapter();
    if (!adapter) return null;
    const device = await adapter.requestDevice();
    const context = options.canvas.getContext(
      "webgpu"
    );
    if (!context) {
      device.destroy();
      return null;
    }
    return new WebGPURenderer(device, context, gpu);
  } catch {
    return null;
  }
}
class WebGPURenderer {
  constructor(device, context, gpu) {
    __publicField(this, "kind", "webgpu");
    __publicField(this, "pipeline");
    __publicField(this, "uniformBuffer");
    __publicField(this, "bindGroup");
    __publicField(this, "instanceBuffer");
    __publicField(this, "capacity", INITIAL_CAPACITY);
    __publicField(this, "instanceData", new Float32Array(INITIAL_CAPACITY * FLOATS_PER_QUAD));
    __publicField(this, "deviceLost", false);
    __publicField(this, "destroyed", false);
    __publicField(this, "format");
    this.device = device;
    this.context = context;
    this.format = gpu.getPreferredCanvasFormat();
    context.configure({
      device,
      format: this.format,
      alphaMode: "premultiplied"
    });
    void device.lost.then(() => {
      this.deviceLost = true;
    });
    const module = device.createShaderModule({
      label: "studio-meter",
      code: meterShader
    });
    this.pipeline = device.createRenderPipeline({
      label: "studio-quads",
      layout: "auto",
      vertex: {
        module,
        entryPoint: "vertexMain",
        buffers: [
          {
            arrayStride: FLOATS_PER_QUAD * 4,
            stepMode: "instance",
            attributes: [
              { shaderLocation: 0, offset: 0, format: "float32x4" },
              { shaderLocation: 1, offset: 16, format: "float32x4" }
            ]
          }
        ]
      },
      fragment: {
        module,
        entryPoint: "fragmentMain",
        targets: [
          {
            format: this.format,
            // Source-over with premultiplied source, matching Canvas2D's
            // default compositing so the two renderers agree on overlaps.
            blend: {
              color: { srcFactor: "one", dstFactor: "one-minus-src-alpha" },
              alpha: { srcFactor: "one", dstFactor: "one-minus-src-alpha" }
            }
          }
        ]
      },
      primitive: { topology: "triangle-list" }
    });
    this.uniformBuffer = device.createBuffer({
      label: "studio-viewport",
      size: 16,
      // vec2f, padded to the 16-byte uniform alignment
      usage: GPUBufferUsage.UNIFORM | GPUBufferUsage.COPY_DST
    });
    this.bindGroup = device.createBindGroup({
      layout: this.pipeline.getBindGroupLayout(0),
      entries: [{ binding: 0, resource: { buffer: this.uniformBuffer } }]
    });
    this.instanceBuffer = this.createInstanceBuffer(this.capacity);
  }
  get lost() {
    return this.deviceLost || this.destroyed;
  }
  resize(width, height, dpr) {
    this.context.canvas.width = Math.max(1, Math.round(width * dpr));
    this.context.canvas.height = Math.max(1, Math.round(height * dpr));
  }
  draw(scene) {
    if (this.lost) return;
    const count = scene.quads.length;
    this.ensureCapacity(count);
    for (let i = 0; i < count; i++) {
      const quad = scene.quads[i];
      const at = i * FLOATS_PER_QUAD;
      this.instanceData[at] = quad.x;
      this.instanceData[at + 1] = quad.y;
      this.instanceData[at + 2] = quad.width;
      this.instanceData[at + 3] = quad.height;
      this.instanceData[at + 4] = quad.color[0];
      this.instanceData[at + 5] = quad.color[1];
      this.instanceData[at + 6] = quad.color[2];
      this.instanceData[at + 7] = quad.color[3];
    }
    this.device.queue.writeBuffer(
      this.uniformBuffer,
      0,
      new Float32Array([scene.width, scene.height, 0, 0])
    );
    if (count > 0) {
      this.device.queue.writeBuffer(
        this.instanceBuffer,
        0,
        this.instanceData,
        0,
        count * FLOATS_PER_QUAD
      );
    }
    const encoder = this.device.createCommandEncoder();
    const pass = encoder.beginRenderPass({
      colorAttachments: [
        {
          view: this.context.getCurrentTexture().createView(),
          clearValue: scene.background ? {
            // Premultiplied, matching the context's alpha mode.
            r: scene.background[0] * scene.background[3],
            g: scene.background[1] * scene.background[3],
            b: scene.background[2] * scene.background[3],
            a: scene.background[3]
          } : { r: 0, g: 0, b: 0, a: 0 },
          loadOp: "clear",
          storeOp: "store"
        }
      ]
    });
    if (count > 0) {
      pass.setPipeline(this.pipeline);
      pass.setBindGroup(0, this.bindGroup);
      pass.setVertexBuffer(0, this.instanceBuffer);
      pass.draw(6, count);
    }
    pass.end();
    this.device.queue.submit([encoder.finish()]);
  }
  destroy() {
    if (this.destroyed) return;
    this.destroyed = true;
    this.instanceBuffer.destroy();
    this.uniformBuffer.destroy();
    this.device.destroy();
  }
  ensureCapacity(count) {
    if (count <= this.capacity) return;
    while (this.capacity < count) this.capacity *= 2;
    this.instanceBuffer.destroy();
    this.instanceBuffer = this.createInstanceBuffer(this.capacity);
    this.instanceData = new Float32Array(this.capacity * FLOATS_PER_QUAD);
  }
  createInstanceBuffer(capacity) {
    return this.device.createBuffer({
      label: "studio-quad-instances",
      size: capacity * FLOATS_PER_QUAD * 4,
      usage: GPUBufferUsage.VERTEX | GPUBufferUsage.COPY_DST
    });
  }
}
const RENDERER_OVERRIDE_KEY = "studio.renderer";
function readPreference() {
  var _a;
  try {
    const stored = (_a = globalThis.localStorage) == null ? void 0 : _a.getItem(RENDERER_OVERRIDE_KEY);
    if (stored === "webgpu" || stored === "canvas2d") return stored;
  } catch {
  }
  return "auto";
}
async function createRenderer(options) {
  const preference = options.preference ?? readPreference();
  if (preference !== "canvas2d") {
    const gpu = await createWebGPURenderer({
      canvas: options.canvas,
      gpu: options.gpu
    });
    if (gpu) return gpu;
  }
  return new Canvas2DRenderer(options.canvas);
}
const FLOOR_DB = -60;
const CEILING_DB = 6;
const WARN_DB = -6;
const GRID_DB = [0, -6, -12, -24, -36, -48];
function meterPosition(linear) {
  if (!(linear > 0)) return 0;
  const db = 20 * Math.log10(linear);
  const clamped = Math.max(FLOOR_DB, Math.min(CEILING_DB, db));
  return (clamped - FLOOR_DB) / (CEILING_DB - FLOOR_DB);
}
function layoutMeter(state, options) {
  const { width, height, palette: palette2 } = options;
  const gap = options.gap ?? 2;
  const playheadHeight = options.playheadHeight ?? 2;
  const quads = [];
  const channels = Math.max(1, state.peak.length);
  const top = playheadHeight > 0 ? playheadHeight + gap : 0;
  const barArea = height - top;
  const barHeight = (barArea - gap * (channels - 1)) / channels;
  if (!(barHeight > 0) || !(width > 0)) {
    return { width, height, background: palette2.background, quads: [] };
  }
  for (const db of GRID_DB) {
    const at = meterPosition(Math.pow(10, db / 20));
    quads.push({
      x: Math.round(at * width),
      y: top,
      width: 1,
      height: barArea,
      color: palette2.grid
    });
  }
  const warnAt = meterPosition(Math.pow(10, WARN_DB / 20));
  const fullAt = meterPosition(1);
  for (let channel = 0; channel < channels; channel++) {
    const y = top + channel * (barHeight + gap);
    const level = meterPosition(state.peak[channel] ?? 0);
    pushBand(
      quads,
      0,
      Math.min(level, warnAt),
      y,
      barHeight,
      width,
      palette2.level
    );
    if (level > warnAt) {
      pushBand(
        quads,
        warnAt,
        Math.min(level, fullAt),
        y,
        barHeight,
        width,
        palette2.warn
      );
    }
    if (level > fullAt) {
      pushBand(quads, fullAt, level, y, barHeight, width, palette2.danger);
    }
    const hold = state.hold[channel] ?? 0;
    if (hold > 0) {
      const at = meterPosition(hold);
      quads.push({
        x: Math.min(width - 2, Math.round(at * width)),
        y,
        width: 2,
        height: barHeight,
        color: hold >= 1 ? palette2.danger : palette2.hold
      });
    }
    if (state.clipped[channel]) {
      quads.push({
        x: width - 3,
        y,
        width: 3,
        height: barHeight,
        color: palette2.danger
      });
    }
  }
  if (playheadHeight > 0 && state.barPhase >= 0) {
    const phase = Math.max(0, Math.min(1, state.barPhase));
    quads.push({
      x: 0,
      y: 0,
      width: Math.max(1, phase * width),
      height: playheadHeight,
      color: palette2.playhead
    });
  }
  return { width, height, background: palette2.background, quads };
}
function pushBand(quads, from, to, y, height, width, color) {
  const left = from * width;
  const right = to * width;
  if (right <= left) return;
  quads.push({ x: left, y, width: right - left, height, color });
}
const palette = {
  background: [0, 0, 0, 1],
  level: [0, 1, 0, 1],
  warn: [1, 1, 0, 1],
  danger: [1, 0, 0, 1],
  hold: [1, 1, 1, 1],
  grid: [0.2, 0.2, 0.2, 1],
  playhead: [0, 0.5, 1, 1]
};
async function probe(preference) {
  const width = 200;
  const height = 40;
  const canvas = document.createElement("canvas");
  canvas.style.width = `${width}px`;
  canvas.style.height = `${height}px`;
  document.body.appendChild(canvas);
  const gpu = navigator.gpu;
  const gpuPresent = Boolean(gpu);
  let adapterPresent = false;
  try {
    adapterPresent = Boolean(await (gpu == null ? void 0 : gpu.requestAdapter()));
  } catch {
    adapterPresent = false;
  }
  try {
    const renderer = await createRenderer({ canvas, preference });
    renderer.resize(width, height, 1);
    const scene = layoutMeter(
      {
        peak: [1, 1],
        hold: [1, 1],
        clipped: [false, false],
        barPhase: 0.5
      },
      { width, height, palette }
    );
    renderer.draw(scene);
    const bitmap = await createImageBitmap(canvas);
    const readback = document.createElement("canvas");
    readback.width = bitmap.width;
    readback.height = bitmap.height;
    const context = readback.getContext("2d");
    let pixel = null;
    if (context) {
      context.drawImage(bitmap, 0, 0);
      const data = context.getImageData(
        4,
        Math.round(height * 0.45),
        1,
        1
      ).data;
      pixel = [data[0], data[1], data[2], data[3]];
    }
    return {
      kind: renderer.kind,
      gpuPresent,
      adapterPresent,
      quads: scene.quads.length,
      pixel
    };
  } catch (error) {
    return {
      kind: "error",
      gpuPresent,
      adapterPresent,
      quads: 0,
      pixel: null,
      error: error instanceof Error ? error.message : String(error)
    };
  }
}
globalThis.studioRenderProbe = probe;
