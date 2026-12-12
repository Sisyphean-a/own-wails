import * as go from "../wailsjs/go/main/App";
import { remotesend as models } from "../wailsjs/go/models";
export interface Fault {
  code: string;
  message: string;
  field?: string;
  remotePath?: string;
  details?: Record<string, string>;
}
export interface Directory {
  id: string;
  name: string;
  path: string;
}
export interface Server {
  id: string;
  syncId?: string;
  name: string;
  host: string;
  port: number;
  username: string;
  authType: "password" | "privateKey";
  privateKeyPath: string;
  rememberSecret: boolean;
  directories: Directory[];
  defaultDirectoryId: string | null;
  hasSavedSecret?: boolean;
}
export interface Settings {
  schemaVersion: number;
  servers: Server[];
}
export interface FileItem {
  id: string;
  relativePath: string;
  isDirectory: boolean;
  localPath: string;
  name: string;
  sizeBytes: string | null;
  state: string;
  bytesSent: string;
  remotePath: string;
  error: Fault | null;
  cleanupPath: string;
}
export interface Challenge {
  id: string;
  kind: string;
  title: string;
  message: string;
  details: Record<string, string>;
}
export interface CleanupArtifact {
  serverName: string;
  endpoint: string;
  path: string;
}
export interface TransferProgress {
  succeededItems: number;
  failedItems: number;
  skippedItems: number;
  totalFiles: number;
  totalDirectories: number;
  processedFiles: number;
  succeededFiles: number;
  failedFiles: number;
  totalBytes: string;
  sentBytes: string;
}
export interface LocalLink {
  path: string;
  target: string;
  kind: string;
  outsideSelection: boolean;
}
export interface Snapshot {
  filesDelta?: boolean;
  baseRevision?: number;
  fileUpdates?: { index: number; file: FileItem }[];
  followDirectoryLinks: boolean;
  localLinks: LocalLink[];
  operationId: string;
  progress: TransferProgress;
  scannedItems: number;
  reconnectAttempt: number;
  reconnectLimit: number;
  kind: string;
  revision: number;
  state: string;
  serverId: string;
  serverName: string;
  remoteDirectory: string;
  files: FileItem[];
  challenge: Challenge | null;
  browser: BrowserLocation | null;
  cleanup: CleanupArtifact[];
  localCleanup: string[];
  error: Fault | null;
}
export interface BrowserLocation {
  path: string;
  home: string;
  parent: string;
}
export interface RemoteDirectory {
  isDirectory: boolean;
  sizeBytes: string;
  selectable: boolean;
  name: string;
  path: string;
  isLink: boolean;
}
export interface DirectoryPage extends BrowserLocation {
  entries: RemoteDirectory[];
}
export interface SendSelection {
  schemaVersion: number;
  lastServerId: string;
  directories: Record<string, string>;
}
export async function rememberTarget(
  serverId: string,
  remoteDirectory: string,
) {
  return unwrap<void>(
    go.RememberSendTarget(new models.SendTarget({ serverId, remoteDirectory })),
  );
}
export interface Bootstrap {
  mode: "manage" | "send" | "receive";
  localDirectory: string;
  files: FileItem[];
  settings: Settings;
  configError: Fault | null;
  sendSelection: SendSelection;
  selectionError: Fault | null;
}
export interface SecretChange {
  operation: "keep" | "set" | "delete";
  value: string;
}
async function unwrap<T>(promise: Promise<models.Result>): Promise<T> {
  const result = await promise;
  if (!result.ok) throw result.error;
  return result.data as T;
}
export async function bootstrap() {
  return unwrap<Bootstrap>(go.GetBootstrap());
}
export async function settings() {
  return unwrap<Settings>(go.GetSettings());
}
export interface Change {
  ID: string; Kind: string; Detail: string;
  Local: Server | null; Incoming: Server | null;
  Credential: boolean; Key: boolean; Missing: boolean; Retained: boolean;
}
export const exportSettings = (ids: string[], password: string, plain: boolean, keys: boolean) =>
  unwrap<string>(go.ExportSettings(ids, password, plain, keys));
export const previewTransfer = (mode: string, password: string, token: string, id: string, keys: boolean) =>
  unwrap<Change[] | null>(go.PreviewTransfer(mode, password, token, id, keys));
export const applyTransfer = (choices: Record<string, string>, auto: boolean) =>
  unwrap<Settings>(go.ApplyTransfer(choices, auto));
export const autoTransfer = () => unwrap<Settings>(go.AutoTransfer());
export const checkSettings = () => unwrap<string>(go.CheckSettings());
export const cancelTransfer = go.CancelTransfer;
export async function save(s: Settings, secrets: Record<string, SecretChange>) {
  return unwrap<Settings>(
    go.SaveSettings(new models.SaveInput({ settings: s, secrets })),
  );
}
export async function start(
  serverId: string,
  remoteDirectory: string,
  fileIds: string[],
  followDirectoryLinks: boolean,
) {
  return unwrap<Snapshot>(
    go.StartTask(new models.StartInput({ serverId, remoteDirectory, fileIds, followDirectoryLinks })),
  );
}
export async function snapshot(id: string) {
  return unwrap<Snapshot>(go.GetOperationSnapshot(id));
}
export async function retry() {
  return unwrap<Snapshot>(go.RetryFailed());
}
export async function test(server: Server, secret: string | null) {
  return unwrap<Snapshot>(
    go.TestConnection(new models.TestInput({ server, secret })),
  );
}
export async function trust(
  serverId: string,
  oldFingerprint: string,
  newFingerprint: string,
) {
  return unwrap<Snapshot>(
    go.UpdateHostTrust(
      new models.TrustUpdate({ serverId, oldFingerprint, newFingerprint }),
    ),
  );
}
export async function answer(s: Pick<Snapshot, "operationId" | "challenge">, decision: string, secret = "") {
  return unwrap<void>(
    go.ResolveChallenge(
      new models.Answer({
        operationId: s.operationId,
        challengeId: s.challenge!.id,
        decision,
        secret,
      }),
    ),
  );
}
export async function cancel(id: string) {
  return unwrap<void>(go.CancelOperation(id));
}
export async function manager() {
  return unwrap<void>(go.OpenManager());
}
export async function openBrowser(server: Server, secret: string | null) {
  return unwrap<Snapshot>(
    go.OpenDirectoryBrowser(new models.TestInput({ server, secret })),
  );
}
export async function openReceiver(serverId: string) {
  return unwrap<Snapshot>(go.OpenReceiver(serverId));
}
export async function retryReceive(operationId: string, copyFile: boolean) {
  return unwrap<Snapshot>(go.RetryReceive(operationId, copyFile));
}
export async function receiveFile(operationId: string, remotePath: string) {
  return unwrap<void>(go.ReceiveFile(new models.ReceiveInput({ operationId, remotePath })));
}
export async function readDirectory(operationId: string, path: string) {
  return unwrap<DirectoryPage>(
    go.ReadRemoteDirectory(new models.BrowserReadInput({ operationId, path })),
  );
}
export async function resolveDirectories(operationId: string, paths: string[]) {
  return unwrap<Directory[]>(
    go.ResolveRemoteDirectories(
      new models.BrowserSelectionInput({ operationId, paths }),
    ),
  );
}
export async function closeBrowser(operationId: string) {
  return unwrap<void>(go.CloseDirectoryBrowser(operationId));
}
export interface IntegrationStatus {
  state: string;
  message: string;
  version: string;
  installedVersion: string;
  directory: string;
  certificateThumbprint: string;
  canInstall: boolean;
  canRemove: boolean;
  versionCount: number;
  oldVersionCount: number;
  cleanupBytes: string;
  canCleanup: boolean;
  cleanupIssues: { path: string; message: string }[];
}
export async function integrationStatus() {
  return unwrap<IntegrationStatus>(go.GetIntegrationStatus());
}
export async function changeIntegration(action: "Install" | "Remove" | "Cleanup") {
  return unwrap<void>(go.ChangeIntegration(action));
}
export async function discoverKeys() {
  return unwrap<string[]>(go.DiscoverPrivateKeys());
}
export async function chooseKey() {
  return unwrap<string>(go.SelectPrivateKey());
}
export async function exit() {
  return unwrap<void>(go.Exit());
}
export async function dirty(value: boolean) {
  return go.SetDirty(value);
}
export function fault(e: unknown): Fault {
  return e && typeof e === "object" && "message" in e
    ? (e as Fault)
    : {
        code: "BRIDGE_FAILED",
        message:
          typeof e === "string"
            ? e
            : "桌面连接不可用，请通过 RemoteSend 应用打开",
      };
}
