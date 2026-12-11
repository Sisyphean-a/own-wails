import assert from "node:assert/strict";
import { test } from "node:test";
import { OperationSession } from "../src/operations.ts";

const flush = () => new Promise(resolve => setImmediate(resolve));
const full = (revision = 1, operationId = "upload") => ({
  operationId, kind: "upload", revision, filesDelta: false,
  state: "uploading", challenge: null, files: [{ id: "a", state: "pending" }, { id: "b", state: "pending" }],
});
const delta = (revision, baseRevision, index = 0) => ({
  ...full(revision), files: null, filesDelta: true, baseRevision,
  fileUpdates: [{ index, file: { id: index === 0 ? "a" : "b", state: "success" } }],
});
const session = overrides => new OperationSession({
  snapshot: async () => full(5), fault: error => error,
  ...overrides,
});

test("文件差量只替换指定文件且不修改上个快照，旧回包不能覆盖新状态", () => {
  const operations = session();
  const first = full();
  operations.accept(first);
  const previous = operations.snapshot;
  operations.accept(delta(3, 1));
  assert.equal(operations.snapshot.files.at(0).state, "success");
  assert.equal(previous.files.at(0).state, "pending");
  assert.equal(first.files[0].state, "pending");
  assert.equal(operations.snapshot.files.at(1), first.files[1]);
  operations.accept(full(2));
  assert.equal(operations.snapshot.revision, 3);
  assert.equal(operations.snapshot.files.at(0).state, "success");
});

test("大清单接收多项差量后保持窗口顺序，终态可以替换整表", () => {
  const operations = session();
  const files = Array.from({ length: 1200 }, (_, i) => ({ id: `file-${i}`, state: "pending" }));
  operations.accept({ ...full(), files });
  const previous = operations.snapshot;
  const fileUpdates = [0, 254, 257, 1100].map(index => ({
    index, file: { ...files[index], state: "success" },
  }));
  operations.accept({ ...delta(2, 1), fileUpdates });
  const next = operations.snapshot.files;
  assert.deepEqual(next.slice(253, 259), [files[253], fileUpdates[1].file,
    files[255], files[256], fileUpdates[2].file, files[258]]);
  assert.equal(next.at(0), fileUpdates[0].file);
  assert.equal(next.at(1100), fileUpdates[3].file);
  assert.equal(previous.files.at(1100), files[1100]);
  assert.equal(previous.files.at(254), files[254]);
  operations.accept({ ...delta(3, 2), fileUpdates: [{ index: 254, file: files[254] }] });
  assert.equal(operations.snapshot.files.at(254), files[254]);
  assert.equal(next.at(254), fileUpdates[1].file);
  operations.accept({ ...full(4), state: "completed", files: [fileUpdates[3].file, files[0]] });
  assert.deepEqual(operations.snapshot.files.slice(0, 20), [fileUpdates[3].file, files[0]]);
  assert.equal(operations.snapshot.files.length, 2);
});

test("丢失差量时只发一次完整快照查询，查询期间的新事件仍能恢复", async () => {
  let resolve, queries = 0;
  const request = new Promise(ok => { resolve = ok; });
  const operations = session({ snapshot: () => { queries++; return request; } });
  operations.accept(full());
  operations.accept(delta(4, 3));
  operations.accept(delta(6, 5, 1));
  assert.equal(queries, 1);
  resolve(full(5));
  await flush();
  assert.equal(operations.snapshot.revision, 6);
  assert.equal(operations.snapshot.files.at(1).state, "success");
});

test("恢复失败明确展示错误，后续最终快照清除错误且保留完整结果", async () => {
  const error = { code: "READ_FAILED", message: "快照读取失败" };
  const operations = session({ snapshot: async () => { throw error; } });
  operations.accept(full());
  operations.accept(delta(4, 3));
  await flush();
  assert.equal(operations.snapshot.error, error);
  operations.accept({ ...full(8), state: "completed", error: null });
  assert.equal(operations.snapshot.error, null);
  assert.equal(operations.snapshot.state, "completed");
});

test("恢复回包和旧任务事件不会覆盖再次发送的新任务", async () => {
  let resolve;
  const request = new Promise(ok => { resolve = ok; });
  const operations = session({ snapshot: () => request });
  operations.accept(full());
  operations.accept(delta(4, 3));
  operations.accept(full(1, "next-upload"));
  resolve(full(5));
  await flush();
  operations.accept(full(9));
  assert.equal(operations.snapshot.operationId, "next-upload");
});
