// One instanced draw call for every rectangle in a scene.
//
// The unit quad is generated from the vertex index rather than read from a
// buffer: six vertices of constant geometry are cheaper to compute than to
// fetch, and it removes a buffer that would have to be created, bound and kept
// alive for no reason.
//
// Per-instance data is the rectangle and its colour, so a scene of N quads is
// one draw with N instances. That is the whole reason this path exists — the
// arrangement canvas and the spectrogram are thousands of rectangles per frame,
// and Canvas2D pays a call per rectangle.

struct Uniforms {
  // Logical size in CSS pixels. Rectangles arrive in the same space, so the
  // shader converts once here rather than the CPU converting every quad.
  viewport: vec2f,
};

@group(0) @binding(0) var<uniform> uniforms: Uniforms;

struct VertexOutput {
  @builtin(position) position: vec4f,
  @location(0) color: vec4f,
};

@vertex
fn vertexMain(
  @builtin(vertex_index) vertexIndex: u32,
  @location(0) rect: vec4f,
  @location(1) color: vec4f,
) -> VertexOutput {
  // Two triangles, counter-clockwise, covering the unit square.
  var corners = array<vec2f, 6>(
    vec2f(0.0, 0.0), vec2f(1.0, 0.0), vec2f(0.0, 1.0),
    vec2f(0.0, 1.0), vec2f(1.0, 0.0), vec2f(1.0, 1.0),
  );

  let corner = corners[vertexIndex];
  let pixel = rect.xy + corner * rect.zw;

  // CSS pixels (origin top-left, y down) to clip space (origin centre, y up).
  let ndc = vec2f(
    pixel.x / uniforms.viewport.x * 2.0 - 1.0,
    1.0 - pixel.y / uniforms.viewport.y * 2.0,
  );

  var out: VertexOutput;
  out.position = vec4f(ndc, 0.0, 1.0);
  out.color = color;
  return out;
}

@fragment
fn fragmentMain(in: VertexOutput) -> @location(0) vec4f {
  // Straight alpha in, premultiplied out: the context is configured for
  // premultiplied alpha, and handing it straight alpha darkens every edge.
  return vec4f(in.color.rgb * in.color.a, in.color.a);
}
