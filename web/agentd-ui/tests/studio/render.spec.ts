import { beforeEach, describe, expect, it, vi } from "vitest";

import { Canvas2DRenderer } from "@/lib/studio/render/canvas2d";
import {
  decayHold,
  layoutMeter,
  meterPosition,
  parseColor,
  CEILING_DB,
  FLOOR_DB,
  GRID_DB,
  WARN_DB,
  type MeterPalette,
  type MeterState,
} from "@/lib/studio/render/layout";
import {
  createRenderer,
  readPreference,
  writePreference,
  RENDERER_OVERRIDE_KEY,
} from "@/lib/studio/render/select";
import { createWebGPURenderer } from "@/lib/studio/render/webgpu";
import type { Color, Scene } from "@/lib/studio/render/types";

const palette: MeterPalette = {
  background: [0, 0, 0, 1],
  level: [0, 1, 0, 1],
  warn: [1, 1, 0, 1],
  danger: [1, 0, 0, 1],
  hold: [1, 1, 1, 1],
  grid: [0.2, 0.2, 0.2, 1],
  playhead: [0, 0.5, 1, 1],
};

function state(over: Partial<MeterState> = {}): MeterState {
  return {
    peak: [0, 0],
    hold: [0, 0],
    clipped: [false, false],
    barPhase: -1,
    ...over,
  };
}

describe("meter scale", () => {
  it("puts silence at the floor and full scale near the top", () => {
    expect(meterPosition(0)).toBe(0);
    // Full scale is not the top: the scale runs to +6 dB so an over reads as
    // headroom consumed rather than as a bar that has simply stopped moving.
    const full = meterPosition(1);
    expect(full).toBeGreaterThan(0.85);
    expect(full).toBeLessThan(1);
    expect(meterPosition(2)).toBeGreaterThan(full);
  });

  it("is monotonic and clamped at both ends", () => {
    let previous = -1;
    for (const linear of [0, 1e-9, 0.001, 0.01, 0.1, 0.5, 1, 2, 100]) {
      const at = meterPosition(linear);
      expect(at).toBeGreaterThanOrEqual(previous);
      expect(at).toBeGreaterThanOrEqual(0);
      expect(at).toBeLessThanOrEqual(1);
      previous = at;
    }
  });

  it("treats negative and NaN input as silence rather than NaN position", () => {
    // A meter fed a broken sample should read zero, not render a NaN-wide quad
    // that a GPU turns into nothing at all.
    expect(meterPosition(-1)).toBe(0);
    expect(meterPosition(NaN)).toBe(0);
  });

  it("places 0 dB where the decibel scale says it should", () => {
    const expected = (0 - FLOOR_DB) / (CEILING_DB - FLOOR_DB);
    expect(meterPosition(1)).toBeCloseTo(expected, 10);
    expect(meterPosition(Math.pow(10, WARN_DB / 20))).toBeCloseTo(
      (WARN_DB - FLOOR_DB) / (CEILING_DB - FLOOR_DB),
      10,
    );
  });
});

describe("peak hold", () => {
  it("jumps instantly to a louder signal", () => {
    // Rising instantly is the whole point: a transient shorter than a frame is
    // exactly what a hold indicator exists to catch.
    expect(decayHold(0.2, 0.9, 0.016)).toBe(0.9);
  });

  it("falls at a constant rate in decibels", () => {
    const after = decayHold(1, 0, 1, 20);
    // 20 dB in one second from full scale is 0.1 linear.
    expect(after).toBeCloseTo(0.1, 6);
  });

  it("never falls below the current level", () => {
    expect(decayHold(1, 0.5, 10)).toBe(0.5);
  });
});

describe("meter layout", () => {
  it("draws one band per channel plus the gridlines", () => {
    const scene = layoutMeter(state({ peak: [0.5, 0.5] }), {
      width: 100,
      height: 20,
      palette,
    });
    expect(scene.width).toBe(100);
    expect(scene.quads.length).toBeGreaterThanOrEqual(GRID_DB.length + 2);
    expect(scene.background).toBe(palette.background);
  });

  it("keeps every quad inside the surface", () => {
    // A quad escaping the viewport is invisible in Canvas2D and undefined-ish
    // in WebGPU, so it would look like a renderer difference rather than a
    // layout bug.
    const scene = layoutMeter(
      state({ peak: [4, 4], hold: [4, 4], clipped: [true, true], barPhase: 1 }),
      { width: 100, height: 20, palette },
    );
    for (const quad of scene.quads) {
      expect(quad.x).toBeGreaterThanOrEqual(0);
      expect(quad.y).toBeGreaterThanOrEqual(0);
      expect(quad.x + quad.width).toBeLessThanOrEqual(100.001);
      expect(quad.y + quad.height).toBeLessThanOrEqual(20.001);
      expect(Number.isFinite(quad.width)).toBe(true);
      expect(quad.width).toBeGreaterThanOrEqual(0);
    }
  });

  it("splits a hot signal into level, warn and danger bands", () => {
    const hot = layoutMeter(state({ peak: [2, 2] }), {
      width: 100,
      height: 20,
      palette,
    });
    const colors = new Set(hot.quads.map((q) => q.color));
    expect(colors.has(palette.level)).toBe(true);
    expect(colors.has(palette.warn)).toBe(true);
    expect(colors.has(palette.danger)).toBe(true);
  });

  it("shows no warn or danger band on a quiet signal", () => {
    const quiet = layoutMeter(state({ peak: [0.05, 0.05] }), {
      width: 100,
      height: 20,
      palette,
    });
    const colors = new Set(quiet.quads.map((q) => q.color));
    expect(colors.has(palette.level)).toBe(true);
    expect(colors.has(palette.warn)).toBe(false);
    expect(colors.has(palette.danger)).toBe(false);
  });

  it("latches the clip indicator", () => {
    const clean = layoutMeter(state({ peak: [0.5, 0.5] }), {
      width: 100,
      height: 20,
      palette,
    });
    const clipping = layoutMeter(
      state({ peak: [0.5, 0.5], clipped: [true, false] }),
      { width: 100, height: 20, palette },
    );
    // Latched, because a clip shown for two frames is a clip nobody sees.
    expect(clipping.quads.length).toBe(clean.quads.length + 1);
  });

  it("hides the playhead when the phase is negative", () => {
    const stopped = layoutMeter(state({ barPhase: -1 }), {
      width: 100,
      height: 20,
      palette,
    });
    const playing = layoutMeter(state({ barPhase: 0.5 }), {
      width: 100,
      height: 20,
      palette,
    });
    expect(stopped.quads.some((q) => q.color === palette.playhead)).toBe(false);

    const head = playing.quads.find((q) => q.color === palette.playhead);
    expect(head?.width).toBeCloseTo(50, 6);
  });

  it("survives a degenerate surface", () => {
    // ResizeObserver fires with a zero rect during layout, and a renderer given
    // NaN geometry fails in ways that are hard to trace back to here.
    for (const [width, height] of [
      [0, 0],
      [1, 1],
      [100, 1],
      [100, 4],
    ]) {
      const scene = layoutMeter(state({ peak: [0.5, 0.5] }), {
        width,
        height,
        palette,
      });
      // Either it draws real geometry or it draws nothing. What it must never
      // do is emit a zero- or negative-sized quad, which Canvas2D ignores and
      // WebGPU turns into a degenerate triangle.
      for (const quad of scene.quads) {
        expect(Number.isFinite(quad.width)).toBe(true);
        expect(Number.isFinite(quad.height)).toBe(true);
        expect(quad.height).toBeGreaterThan(0);
        expect(quad.width).toBeGreaterThan(0);
      }
    }
    expect(
      layoutMeter(state({ peak: [0.5, 0.5] }), { width: 0, height: 0, palette })
        .quads,
    ).toEqual([]);
  });

  it("handles a mono signal", () => {
    const scene = layoutMeter(
      { peak: [0.5], hold: [0.5], clipped: [false], barPhase: -1 },
      { width: 100, height: 20, palette },
    );
    expect(scene.quads.length).toBeGreaterThan(GRID_DB.length);
  });
});

describe("colour parsing", () => {
  const fallback: Color = [1, 0, 1, 1];

  it("reads this app's bare channel triples", () => {
    // The palette is Tailwind-style tokens: `--color-live: 82 214 163`. A
    // parser that only understood rgb() would return the fallback for every
    // colour in the app and render the meter in placeholder shades.
    expect(parseColor("82 214 163", fallback)).toEqual([
      82 / 255,
      214 / 255,
      163 / 255,
      1,
    ]);
  });

  it("reads hex in three, four, six and eight digits", () => {
    expect(parseColor("#fff", fallback)).toEqual([1, 1, 1, 1]);
    expect(parseColor("#ffffff", fallback)).toEqual([1, 1, 1, 1]);
    expect(parseColor("#000000ff", fallback)).toEqual([0, 0, 0, 1]);
    expect(parseColor("#f00f", fallback)).toEqual([1, 0, 0, 1]);
  });

  it("reads rgb and rgba in comma and space syntax", () => {
    expect(parseColor("rgb(255, 0, 0)", fallback)).toEqual([1, 0, 0, 1]);
    expect(parseColor("rgba(0, 0, 0, 0.5)", fallback)).toEqual([0, 0, 0, 0.5]);
    expect(parseColor("rgb(255 0 0 / 0.25)", fallback)).toEqual([
      1, 0, 0, 0.25,
    ]);
  });

  it("falls back rather than throwing on nonsense", () => {
    for (const text of ["", "not a colour", "#12345", "rgb(1)"]) {
      expect(parseColor(text, fallback)).toEqual(fallback);
    }
  });
});

describe("renderer selection", () => {
  beforeEach(() => {
    globalThis.localStorage?.clear();
    // GPUBufferUsage is a browser global that jsdom does not define. Without it
    // the renderer throws a ReferenceError, the loader's catch turns that into
    // "no WebGPU here", and every selection test below would pass by choosing
    // Canvas2D for entirely the wrong reason.
    (globalThis as Record<string, unknown>).GPUBufferUsage = {
      UNIFORM: 0x40,
      COPY_DST: 0x08,
      VERTEX: 0x20,
    };
  });

  /** A canvas whose contexts are controllable, so no real GPU is involved. */
  function fakeCanvas(contexts: Record<string, unknown>) {
    return {
      width: 0,
      height: 0,
      getContext: (id: string) => contexts[id] ?? null,
      getBoundingClientRect: () => ({ width: 100, height: 20 }),
    } as unknown as HTMLCanvasElement;
  }

  const canvas2d = {
    setTransform: vi.fn(),
    clearRect: vi.fn(),
    fillRect: vi.fn(),
    fillStyle: "",
  };

  it("prefers WebGPU when a device can be acquired", async () => {
    const renderer = await createRenderer({
      canvas: fakeCanvas({ "2d": canvas2d, webgpu: gpuContext() }),
      gpu: fakeGpu(),
    });
    expect(renderer.kind).toBe("webgpu");
  });

  it("falls back to Canvas2D when there is no GPU at all", async () => {
    const renderer = await createRenderer({
      canvas: fakeCanvas({ "2d": canvas2d }),
      gpu: undefined,
      preference: "auto",
    });
    expect(renderer.kind).toBe("canvas2d");
  });

  it("falls back when an adapter is refused", async () => {
    const gpu = {
      ...fakeGpu(),
      requestAdapter: async () => null,
    } as unknown as GPU;
    const renderer = await createRenderer({
      canvas: fakeCanvas({ "2d": canvas2d, webgpu: gpuContext() }),
      gpu,
    });
    expect(renderer.kind).toBe("canvas2d");
  });

  it("falls back when the canvas refuses a webgpu context", async () => {
    // Measured in Phase 0: OffscreenCanvas returns null for "webgpu" on both
    // engines even though navigator.gpu exists. Holding a device with nowhere
    // to draw would be worse than not asking.
    const renderer = await createRenderer({
      canvas: fakeCanvas({ "2d": canvas2d }),
      gpu: fakeGpu(),
    });
    expect(renderer.kind).toBe("canvas2d");
  });

  it("honours a forced Canvas2D preference without touching the GPU", async () => {
    const requestAdapter = vi.fn();
    const renderer = await createRenderer({
      canvas: fakeCanvas({ "2d": canvas2d, webgpu: gpuContext() }),
      gpu: { ...fakeGpu(), requestAdapter } as unknown as GPU,
      preference: "canvas2d",
    });
    expect(renderer.kind).toBe("canvas2d");
    expect(requestAdapter).not.toHaveBeenCalled();
  });

  it("still falls back when a forced WebGPU cannot be honoured", async () => {
    // Forcing is a debugging aid, not a promise the hardware made.
    const renderer = await createRenderer({
      canvas: fakeCanvas({ "2d": canvas2d }),
      gpu: undefined,
      preference: "webgpu",
    });
    expect(renderer.kind).toBe("canvas2d");
  });

  it("persists and clears the override", () => {
    expect(readPreference()).toBe("auto");
    writePreference("canvas2d");
    expect(globalThis.localStorage.getItem(RENDERER_OVERRIDE_KEY)).toBe(
      "canvas2d",
    );
    expect(readPreference()).toBe("canvas2d");
    writePreference("auto");
    expect(readPreference()).toBe("auto");
  });

  it("ignores a stored value it does not recognise", () => {
    globalThis.localStorage.setItem(RENDERER_OVERRIDE_KEY, "opengl");
    expect(readPreference()).toBe("auto");
  });

  it("returns null rather than throwing when device creation fails", async () => {
    const gpu = {
      getPreferredCanvasFormat: () => "bgra8unorm",
      requestAdapter: async () => ({
        requestDevice: async () => {
          throw new Error("device lost during creation");
        },
      }),
    } as unknown as GPU;
    expect(
      await createWebGPURenderer({
        canvas: fakeCanvas({ webgpu: gpuContext() }),
        gpu,
      }),
    ).toBeNull();
  });
});

describe("Canvas2D renderer", () => {
  function harness() {
    const calls: string[] = [];
    const context = {
      setTransform: vi.fn((...args: number[]) =>
        calls.push(`transform(${args.join(",")})`),
      ),
      clearRect: vi.fn(() => calls.push("clear")),
      fillRect: vi.fn((x: number, y: number, w: number, h: number) =>
        calls.push(`fill(${x},${y},${w},${h})`),
      ),
      fillStyle: "",
    };
    const canvas = {
      width: 0,
      height: 0,
      getContext: () => context,
    } as unknown as HTMLCanvasElement;
    return { canvas, context, calls };
  }

  const scene: Scene = {
    width: 100,
    height: 20,
    background: [0, 0, 0, 1],
    quads: [{ x: 1, y: 2, width: 3, height: 4, color: [1, 0, 0, 1] }],
  };

  it("scales the backing store by the device pixel ratio", () => {
    const { canvas, ...rest } = harness();
    const renderer = new Canvas2DRenderer(canvas);
    renderer.resize(100, 20, 2);
    // Device pixels in the backing store, CSS pixels in the scene: a canvas
    // sized without the ratio is the classic blurry-on-retina bug.
    expect(canvas.width).toBe(200);
    expect(canvas.height).toBe(40);
    void rest;
  });

  it("sets the transform absolutely, so it does not compound per frame", () => {
    const { canvas, context } = harness();
    const renderer = new Canvas2DRenderer(canvas);
    renderer.resize(100, 20, 2);
    renderer.draw(scene);
    renderer.draw(scene);
    // Using scale() instead would give dpr² on the second frame and nothing
    // would be visible.
    for (const call of context.setTransform.mock.calls) {
      expect(call).toEqual([2, 0, 0, 2, 0, 0]);
    }
  });

  it("draws the background and every quad", () => {
    const { canvas, calls } = harness();
    const renderer = new Canvas2DRenderer(canvas);
    renderer.resize(100, 20, 1);
    renderer.draw(scene);
    expect(calls).toContain("fill(0,0,100,20)");
    expect(calls).toContain("fill(1,2,3,4)");
  });

  it("reports itself lost after destruction and stops drawing", () => {
    const { canvas, context } = harness();
    const renderer = new Canvas2DRenderer(canvas);
    expect(renderer.lost).toBe(false);
    renderer.destroy();
    expect(renderer.lost).toBe(true);
    context.fillRect.mockClear();
    renderer.draw(scene);
    expect(context.fillRect).not.toHaveBeenCalled();
  });
});

describe("WebGPU renderer", () => {
  beforeEach(() => {
    (globalThis as Record<string, unknown>).GPUBufferUsage = {
      UNIFORM: 0x40,
      COPY_DST: 0x08,
      VERTEX: 0x20,
    };
  });

  function harness() {
    const draws: Array<{ vertices: number; instances: number }> = [];
    const writes: Array<{ length: number }> = [];
    let resolveLost: (reason: unknown) => void = () => {};
    const lost = new Promise((resolve) => {
      resolveLost = resolve;
    });

    const device = {
      lost,
      createShaderModule: vi.fn(() => ({})),
      createRenderPipeline: vi.fn(() => ({ getBindGroupLayout: () => ({}) })),
      createBuffer: vi.fn(() => ({ destroy: vi.fn() })),
      createBindGroup: vi.fn(() => ({})),
      createCommandEncoder: () => ({
        beginRenderPass: () => ({
          setPipeline: vi.fn(),
          setBindGroup: vi.fn(),
          setVertexBuffer: vi.fn(),
          draw: (vertices: number, instances: number) =>
            draws.push({ vertices, instances }),
          end: vi.fn(),
        }),
        finish: () => ({}),
      }),
      queue: {
        writeBuffer: (
          _b: unknown,
          _o: number,
          data: Float32Array,
          _do?: number,
          size?: number,
        ) => writes.push({ length: size ?? data.length }),
        submit: vi.fn(),
      },
      destroy: vi.fn(),
    };

    const gpu = {
      getPreferredCanvasFormat: () => "bgra8unorm",
      requestAdapter: async () => ({ requestDevice: async () => device }),
    } as unknown as GPU;

    const context = gpuContext();
    const canvas = {
      width: 0,
      height: 0,
      getContext: (id: string) => (id === "webgpu" ? context : null),
    } as unknown as HTMLCanvasElement;

    return {
      gpu,
      canvas,
      device,
      draws,
      writes,
      markLost: () => resolveLost({}),
    };
  }

  function sceneOf(count: number): Scene {
    return {
      width: 100,
      height: 20,
      quads: Array.from({ length: count }, (_, i) => ({
        x: i,
        y: 0,
        width: 1,
        height: 1,
        color: [1, 1, 1, 1] as Color,
      })),
    };
  }

  it("draws a whole scene in one instanced call", async () => {
    const { gpu, canvas, draws } = harness();
    const renderer = await createWebGPURenderer({ canvas, gpu });
    renderer!.draw(sceneOf(500));

    // This is the entire performance argument for the GPU path: Canvas2D costs
    // a call per rectangle, this costs one call for all of them.
    expect(draws).toEqual([{ vertices: 6, instances: 500 }]);
  });

  it("grows its instance buffer instead of dropping quads", async () => {
    const { gpu, canvas, draws, device } = harness();
    const renderer = await createWebGPURenderer({ canvas, gpu });

    renderer!.draw(sceneOf(10));
    const buffersBefore = device.createBuffer.mock.calls.length;
    // Well past the initial 256-instance capacity.
    renderer!.draw(sceneOf(5000));

    expect(draws.at(-1)).toEqual({ vertices: 6, instances: 5000 });
    expect(device.createBuffer.mock.calls.length).toBeGreaterThan(
      buffersBefore,
    );
  });

  it("reallocates geometrically, not on every frame", async () => {
    const { gpu, canvas, device } = harness();
    const renderer = await createWebGPURenderer({ canvas, gpu });
    renderer!.draw(sceneOf(300));
    const after = device.createBuffer.mock.calls.length;
    // A scene growing by one quad per frame must not reallocate every frame.
    for (let count = 301; count < 400; count++) renderer!.draw(sceneOf(count));
    expect(device.createBuffer.mock.calls.length).toBe(after);
  });

  it("uploads only the quads in the scene", async () => {
    const { gpu, canvas, writes } = harness();
    const renderer = await createWebGPURenderer({ canvas, gpu });
    renderer!.draw(sceneOf(3));
    // Eight floats per quad; sending the whole capacity every frame would cost
    // a megabyte of PCIe traffic to draw three rectangles.
    expect(writes.some((write) => write.length === 24)).toBe(true);
  });

  it("scales the backing store by the device pixel ratio", async () => {
    const { gpu, canvas } = harness();
    const renderer = await createWebGPURenderer({ canvas, gpu });
    renderer!.resize(100, 20, 3);
    // The shader still works in CSS pixels, so only the backing store changes.
    expect(
      (renderer as unknown as { context: GPUCanvasContext }).context.canvas
        .width,
    ).toBe(300);
  });

  it("reports itself lost when the device goes away", async () => {
    const { gpu, canvas, markLost, draws } = harness();
    const renderer = await createWebGPURenderer({ canvas, gpu });
    expect(renderer!.lost).toBe(false);

    // A driver update, a sleep/wake cycle, or a background tab being reclaimed.
    markLost();
    await Promise.resolve();
    await Promise.resolve();

    expect(renderer!.lost).toBe(true);
    // And it stops drawing, rather than throwing into the animation loop.
    draws.length = 0;
    renderer!.draw(sceneOf(4));
    expect(draws).toEqual([]);
  });

  it("releases the device on destroy", async () => {
    const { gpu, canvas, device } = harness();
    const renderer = await createWebGPURenderer({ canvas, gpu });
    renderer!.destroy();
    expect(device.destroy).toHaveBeenCalled();
    expect(renderer!.lost).toBe(true);
  });

  it("handles an empty scene without a draw call", async () => {
    const { gpu, canvas, draws } = harness();
    const renderer = await createWebGPURenderer({ canvas, gpu });
    renderer!.draw({ width: 100, height: 20, quads: [] });
    expect(draws).toEqual([]);
  });
});

/** A WebGPU device stub: records nothing, refuses nothing. */
function fakeGpu(): GPU {
  const buffer = () => ({ destroy: vi.fn() });
  const device = {
    lost: new Promise(() => {}),
    createShaderModule: () => ({}),
    createRenderPipeline: () => ({ getBindGroupLayout: () => ({}) }),
    createBuffer: buffer,
    createBindGroup: () => ({}),
    createCommandEncoder: () => ({
      beginRenderPass: () => ({
        setPipeline: vi.fn(),
        setBindGroup: vi.fn(),
        setVertexBuffer: vi.fn(),
        draw: vi.fn(),
        end: vi.fn(),
      }),
      finish: () => ({}),
    }),
    queue: { writeBuffer: vi.fn(), submit: vi.fn() },
    destroy: vi.fn(),
  };
  return {
    getPreferredCanvasFormat: () => "bgra8unorm",
    requestAdapter: async () => ({ requestDevice: async () => device }),
  } as unknown as GPU;
}

function gpuContext() {
  return {
    configure: vi.fn(),
    canvas: { width: 0, height: 0 },
    getCurrentTexture: () => ({ createView: () => ({}) }),
  };
}
