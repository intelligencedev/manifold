import meterShader from "./shaders/meter.wgsl?raw";
import type { Renderer, Scene } from "./types";

/**
 * The WebGPU renderer.
 *
 * Every rectangle in a scene becomes one instance of a unit quad, so a frame is
 * a single draw call regardless of how many rectangles it contains. That is the
 * entire performance argument: Canvas2D costs a call per rectangle, which is
 * fine for a meter and not fine for an arrangement canvas or a spectrogram.
 *
 * Phase 0 measured WebGPU as available in both WKWebView and Chromium, so this
 * is the normal path on both hosts rather than a progressive enhancement — but
 * it is still built behind the seam, because "available" and "acquired" are
 * different questions on a machine with a busy or missing GPU.
 */

/** Floats per instance: x, y, width, height, r, g, b, a. */
const FLOATS_PER_QUAD = 8;

/** Instances the buffer starts at; it grows geometrically from here. */
const INITIAL_CAPACITY = 256;

export interface WebGPURendererOptions {
  canvas: HTMLCanvasElement | OffscreenCanvas;
  /** Injected in tests. Defaults to `navigator.gpu`. */
  gpu?: GPU;
}

/**
 * Acquires a device and builds the pipeline.
 *
 * Async because adapter and device requests are, and there is no synchronous
 * alternative. Returns null rather than throwing when WebGPU is unavailable or
 * a device cannot be had: that is an expected outcome on plenty of machines, and
 * the caller's response is to use Canvas2D, not to handle an exception.
 */
export async function createWebGPURenderer(
  options: WebGPURendererOptions,
): Promise<WebGPURenderer | null> {
  const gpu = options.gpu ?? (navigator as Navigator & { gpu?: GPU }).gpu;
  if (!gpu) return null;

  try {
    const adapter = await gpu.requestAdapter();
    if (!adapter) return null;

    const device = await adapter.requestDevice();
    const context = options.canvas.getContext(
      "webgpu",
    ) as GPUCanvasContext | null;
    // An OffscreenCanvas can refuse a webgpu context even where the API exists;
    // Phase 0 measured exactly that on both engines. Returning null keeps the
    // caller on Canvas2D instead of leaving a dead renderer holding a device.
    if (!context) {
      device.destroy();
      return null;
    }

    return new WebGPURenderer(device, context, gpu);
  } catch {
    return null;
  }
}

export class WebGPURenderer implements Renderer {
  readonly kind = "webgpu" as const;

  private readonly pipeline: GPURenderPipeline;
  private readonly uniformBuffer: GPUBuffer;
  private readonly bindGroup: GPUBindGroup;
  private instanceBuffer: GPUBuffer;
  private capacity = INITIAL_CAPACITY;
  private instanceData = new Float32Array(INITIAL_CAPACITY * FLOATS_PER_QUAD);

  private deviceLost = false;
  private destroyed = false;
  private readonly format: GPUTextureFormat;

  constructor(
    private readonly device: GPUDevice,
    private readonly context: GPUCanvasContext,
    gpu: GPU,
  ) {
    this.format = gpu.getPreferredCanvasFormat();
    context.configure({
      device,
      format: this.format,
      alphaMode: "premultiplied",
    });

    // A device is not permanent: a driver update, a sleep/wake cycle, or the
    // browser reclaiming a background tab's resources all end it. Without this
    // the canvas would freeze on its last frame and look like a hung UI.
    void device.lost.then(() => {
      this.deviceLost = true;
    });

    const module = device.createShaderModule({
      label: "studio-meter",
      code: meterShader,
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
              { shaderLocation: 1, offset: 16, format: "float32x4" },
            ],
          },
        ],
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
              alpha: { srcFactor: "one", dstFactor: "one-minus-src-alpha" },
            },
          },
        ],
      },
      primitive: { topology: "triangle-list" },
    });

    this.uniformBuffer = device.createBuffer({
      label: "studio-viewport",
      size: 16, // vec2f, padded to the 16-byte uniform alignment
      usage: GPUBufferUsage.UNIFORM | GPUBufferUsage.COPY_DST,
    });

    this.bindGroup = device.createBindGroup({
      layout: this.pipeline.getBindGroupLayout(0),
      entries: [{ binding: 0, resource: { buffer: this.uniformBuffer } }],
    });

    this.instanceBuffer = this.createInstanceBuffer(this.capacity);
  }

  get lost(): boolean {
    return this.deviceLost || this.destroyed;
  }

  resize(width: number, height: number, dpr: number): void {
    // Only the backing store scales. The shader keeps working in CSS pixels, so
    // nothing downstream of layout has to know about the display ratio.
    this.context.canvas.width = Math.max(1, Math.round(width * dpr));
    this.context.canvas.height = Math.max(1, Math.round(height * dpr));
  }

  draw(scene: Scene): void {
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
      new Float32Array([scene.width, scene.height, 0, 0]),
    );
    if (count > 0) {
      this.device.queue.writeBuffer(
        this.instanceBuffer,
        0,
        this.instanceData,
        0,
        count * FLOATS_PER_QUAD,
      );
    }

    const encoder = this.device.createCommandEncoder();
    const pass = encoder.beginRenderPass({
      colorAttachments: [
        {
          view: this.context.getCurrentTexture().createView(),
          clearValue: scene.background
            ? {
                // Premultiplied, matching the context's alpha mode.
                r: scene.background[0] * scene.background[3],
                g: scene.background[1] * scene.background[3],
                b: scene.background[2] * scene.background[3],
                a: scene.background[3],
              }
            : { r: 0, g: 0, b: 0, a: 0 },
          loadOp: "clear",
          storeOp: "store",
        },
      ],
    });

    if (count > 0) {
      pass.setPipeline(this.pipeline);
      pass.setBindGroup(0, this.bindGroup);
      pass.setVertexBuffer(0, this.instanceBuffer);
      // Six vertices, `count` instances: one draw call for the whole scene.
      pass.draw(6, count);
    }

    pass.end();
    this.device.queue.submit([encoder.finish()]);
  }

  destroy(): void {
    if (this.destroyed) return;
    this.destroyed = true;
    this.instanceBuffer.destroy();
    this.uniformBuffer.destroy();
    this.device.destroy();
  }

  private ensureCapacity(count: number): void {
    if (count <= this.capacity) return;
    // Doubling rather than fitting exactly: a scene that grows by one quad per
    // frame would otherwise reallocate every frame.
    while (this.capacity < count) this.capacity *= 2;
    this.instanceBuffer.destroy();
    this.instanceBuffer = this.createInstanceBuffer(this.capacity);
    this.instanceData = new Float32Array(this.capacity * FLOATS_PER_QUAD);
  }

  private createInstanceBuffer(capacity: number): GPUBuffer {
    return this.device.createBuffer({
      label: "studio-quad-instances",
      size: capacity * FLOATS_PER_QUAD * 4,
      usage: GPUBufferUsage.VERTEX | GPUBufferUsage.COPY_DST,
    });
  }
}
