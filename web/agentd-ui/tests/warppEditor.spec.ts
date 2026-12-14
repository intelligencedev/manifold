import { beforeEach, describe, expect, it, vi } from "vitest";
import { createPinia, setActivePinia } from "pinia";

vi.mock("@/api/warpp", () => ({
  fetchCatalog: vi.fn(async () => ({
    manifests: [
      {
        type: "data.stringify",
        title: "Stringify",
        category: "data",
        inputs: [{ name: "value", type: "T", required: true }],
        outputs: [{ name: "text", type: "text" }],
      },
      {
        type: "logic.coalesce",
        title: "Coalesce",
        category: "logic",
        inputs: [
          { name: "values", type: "T", required: true, variadic: "list" },
        ],
        outputs: [{ name: "value", type: "T" }],
      },
      {
        type: "control.map",
        title: "Map",
        category: "control",
        inputs: [{ name: "items", type: "list<T>", required: true }],
        outputs: [{ name: "results", type: "dynamic:body" }],
      },
    ],
    coercions: [
      ["number", "text"],
      ["boolean", "text"],
    ],
    workflows: [],
  })),
  listWorkflows: vi.fn(async () => ({ workflows: [] })),
  saveWorkflow: vi.fn(async (_id: string, p: unknown) => p),
  deleteWorkflow: vi.fn(async () => {}),
  validateWorkflow: vi.fn(async () => ({ valid: true })),
  WarppValidationError: class extends Error {},
}));

import { deleteWorkflow, listWorkflows, saveWorkflow } from "@/api/warpp";
import { useWarppEditor } from "@/stores/warppEditor";

describe("warppEditor", () => {
  beforeEach(async () => {
    setActivePinia(createPinia());
    const store = useWarppEditor();
    await store.loadCatalog();
    store.create("wf", "WF");
  });

  it("adds nodes with unique scope-local ids and derives edges from wires", () => {
    const store = useWarppEditor();
    const a = store.addNode("data.stringify", { x: 0, y: 0 });
    const b = store.addNode("data.stringify", { x: 200, y: 0 });
    expect(a).not.toBe(b);
    expect(store.wire(a, "text", b, "value")).toBe(true);
    const node = store.nodeAtPath(b)!;
    expect(node.inputs!.value).toEqual({ from: `${a}.text` });
    const edge = store.flowEdges.find((e) => e.target === b);
    expect(edge).toBeTruthy();
    expect(edge!.sourceHandle).toBe("text");
  });

  it("appends to list-variadic ports", () => {
    const store = useWarppEditor();
    const a = store.addNode("data.stringify", { x: 0, y: 0 });
    const b = store.addNode("data.stringify", { x: 0, y: 100 });
    const c = store.addNode("logic.coalesce", { x: 200, y: 50 });
    store.wire(a, "text", c, "values");
    store.wire(b, "text", c, "values");
    const bindings = store.nodeAtPath(c)!.inputs!.values as { from: string }[];
    expect(bindings).toHaveLength(2);
  });

  it("map children live in the body and render as flat nodes", () => {
    const store = useWarppEditor();
    const m = store.addNode("control.map", { x: 0, y: 0 });
    const child = store.addNode("data.stringify", { x: 10, y: 10 }, m);
    expect(child).toBe(`${m}::${child.split("::")[1]}`);
    const mapNode = store.nodeAtPath(m)!;
    expect(mapNode.body!.nodes).toHaveLength(1);
    // The child stays nested in the map body (document), but renders as a flat
    // Vue Flow node in absolute coordinates — no parentNode, so dragging never
    // clamps it to the parent or moves the group. (Regression: teleport/group-move.)
    const vf = store.flowNodes.find((n) => n.id === child)!;
    expect(vf).toBeTruthy();
    expect(vf.parentNode).toBeUndefined();
    expect(vf.position).toEqual({ x: 10, y: 10 });
  });

  it("removeNode strips dangling bindings", () => {
    const store = useWarppEditor();
    const a = store.addNode("data.stringify", { x: 0, y: 0 });
    const b = store.addNode("data.stringify", { x: 200, y: 0 });
    store.wire(a, "text", b, "value");
    store.removeNode(a);
    expect(store.nodeAtPath(b)!.inputs!.value).toBeUndefined();
    expect(store.flowEdges).toHaveLength(0);
  });

  it("opens a new workflow as a draft and keeps edits made during a save", async () => {
    const store = useWarppEditor();
    expect(store.dirty).toBe(true);
    let finish!: () => void;
    vi.mocked(saveWorkflow).mockImplementationOnce(
      (_id, payload) =>
        new Promise((resolve) => {
          finish = () => resolve(payload);
        }),
    );
    const saving = store.save();
    store.addNode("data.stringify", { x: 0, y: 0 });
    finish();
    await saving;
    expect(store.dirty).toBe(true);
  });
  it("imports a template into an unpublished draft without saving it", () => {
    const store = useWarppEditor();
    vi.mocked(saveWorkflow).mockClear();
    store.importTemplate(
      JSON.stringify({
        version: 1,
        document: {
          id: "flow-copy",
          name: "copy",
          nodes: [{ id: "item", type: "data.stringify" }],
        },
        canvas: { nodes: { item: { x: 3, y: 5 } } },
      }),
    );
    expect(store.doc?.id).toBe("flow-copy");
    expect(store.dirty).toBe(true);
    expect(store.canvas.nodes?.item?.x).toBe(3);
    expect(saveWorkflow).not.toHaveBeenCalled();
    expect(() => store.importTemplate("{}")).toThrow();
    expect(store.doc?.id).toBe("flow-copy");
  });

  it("setLiteral marks dirty and survives save payload", async () => {
    const store = useWarppEditor();
    const a = store.addNode("data.stringify", { x: 0, y: 0 });
    store.setLiteral(a, "value", "hello");
    expect(store.dirty).toBe(true);
    expect(store.nodeAtPath(a)!.inputs!.value).toEqual({ value: "hello" });
    await store.save();
    expect(store.dirty).toBe(false);
  });

  it("remove deletes via the API and refreshes the list", async () => {
    const store = useWarppEditor();
    vi.mocked(deleteWorkflow).mockClear();
    vi.mocked(listWorkflows).mockClear();
    await store.remove("wf");
    expect(vi.mocked(deleteWorkflow)).toHaveBeenCalledWith("wf");
    expect(vi.mocked(listWorkflows)).toHaveBeenCalledTimes(1);
  });

  it("remove clears the editor when deleting the open workflow", async () => {
    const store = useWarppEditor();
    expect(store.doc?.id).toBe("wf");
    await store.remove("wf");
    expect(store.doc).toBeNull();
    expect(store.selectedPath).toBeNull();
    expect(store.dirty).toBe(false);
  });

  it("remove keeps the open workflow when deleting a different one", async () => {
    const store = useWarppEditor();
    await store.remove("some-other-id");
    expect(store.doc?.id).toBe("wf");
  });
});
