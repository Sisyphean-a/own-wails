#include <aclapi.h>
#include <algorithm>
#include <atomic>
#include <filesystem>
#include <memory>
#include <sddl.h>
#include <shlobj.h>
#include <shlwapi.h>
#include <shobjidl.h>
#include <string>
#include <string_view>
#include <vector>
#include <windows.h>
#include <wrl.h>

using namespace Microsoft::WRL;
namespace {
HINSTANCE instance{};
std::atomic<long> objects{0};
std::atomic<long> locks{0};
const CLSID CommandID = {0x8a4c8442,
                         0x356c,
                         0x4ebb,
                         {0xb8, 0x11, 0x21, 0x99, 0x44, 0x21, 0x04, 0x61}};
const CLSID ClassicCommandID = {0xe55b32ad,
                                0x9765,
                                0x45ec,
                                {0x98, 0x31, 0x55, 0x09, 0x5c, 0x12, 0xcf, 0xb9}};
const CLSID ReceiveCommandID = {0xf1560fb4,0x5bf1,0x43bf,{0x9e,0x5b,0x76,0xa9,0x4a,0xc3,0x80,0x5e}};
const CLSID ClassicReceiveCommandID = {0x322e4c39,0xbc57,0x4384,{0x97,0x6e,0x56,0x4a,0xc9,0x83,0xd5,0xb1}};
struct Failure {
  HRESULT hr;
  std::wstring message;
};
void Check(bool ok, const wchar_t *message) {
  if (!ok) {
    DWORD err = GetLastError();
    throw Failure{err ? HRESULT_FROM_WIN32(err) : E_FAIL, message};
  }
}
void CheckHR(HRESULT hr, const wchar_t *message) {
  if (FAILED(hr))
    throw Failure{hr, message};
}
struct Handle {
  HANDLE h{INVALID_HANDLE_VALUE};
  explicit Handle(HANDLE value) : h(value) {}
  ~Handle() {
    if (h != INVALID_HANDLE_VALUE && h != nullptr)
      CloseHandle(h);
  }
  Handle(const Handle &) = delete;
  Handle &operator=(const Handle &) = delete;
};
struct FreeLocal {
  void operator()(void *value) const {
    if (value)
      LocalFree(value);
  }
};
std::wstring ModulePath() {
  std::vector<wchar_t> buffer(32768);
  DWORD n = GetModuleFileNameW(instance, buffer.data(),
                               static_cast<DWORD>(buffer.size()));
  Check(n > 0 && n < buffer.size(), L"无法取得右键扩展安装位置");
  return {buffer.data(), n};
}
bool PreferClassicReceive() {
  // Rule: 只识别已知的强制经典菜单设置；不写系统设置，也不隐藏缺少经典入口时的获取命令。
  wchar_t overrideValue[2]{};
  DWORD size = sizeof(overrideValue);
  if (RegGetValueW(HKEY_CURRENT_USER,
                   L"Software\\Classes\\CLSID\\{86ca1aa0-34aa-4e8b-a509-50c905bae2a2}\\InprocServer32",
                   nullptr, RRF_RT_REG_SZ, nullptr, overrideValue, &size) != ERROR_SUCCESS ||
      size != sizeof(wchar_t) || overrideValue[0] != L'\0')
    return false;

  constexpr auto verb = L"Software\\Classes\\Directory\\Background\\shell\\RemoteSendReceiveFile";
  wchar_t owner[40]{};
  size = sizeof(owner);
  if (RegGetValueW(HKEY_CURRENT_USER, verb, L"RemoteSendOwner", RRF_RT_REG_SZ,
                   nullptr, owner, &size) != ERROR_SUCCESS ||
      std::wstring_view(owner) != L"RemoteSend.PortableIntegration.v1")
    return false;
  wchar_t handler[39]{};
  size = sizeof(handler);
  CLSID id{};
  if (RegGetValueW(HKEY_CURRENT_USER, verb, L"ExplorerCommandHandler", RRF_RT_REG_SZ,
                   nullptr, handler, &size) != ERROR_SUCCESS ||
      FAILED(CLSIDFromString(handler, &id)) || id != ClassicReceiveCommandID)
    return false;

  try {
    const auto module = ModulePath();
    std::vector<wchar_t> registered(module.size() + 1);
    size = static_cast<DWORD>(registered.size() * sizeof(wchar_t));
    return RegGetValueW(HKEY_CURRENT_USER,
                        L"Software\\Classes\\CLSID\\{322E4C39-BC57-4384-976E-564AC983D5B1}\\InprocServer32",
                        nullptr, RRF_RT_REG_SZ, nullptr, registered.data(), &size) == ERROR_SUCCESS &&
           CompareStringOrdinal(registered.data(), -1, module.c_str(), -1, TRUE) == CSTR_EQUAL;
  } catch (const Failure &) {
    return false;
  }
}
std::wstring UserSID() {
  HANDLE raw{};
  Check(OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &raw),
        L"无法读取当前用户");
  Handle token(raw);
  DWORD size{};
  GetTokenInformation(token.h, TokenUser, nullptr, 0, &size);
  std::vector<BYTE> data(size);
  Check(GetTokenInformation(token.h, TokenUser, data.data(), size, &size),
        L"无法读取当前用户标识");
  LPWSTR text{};
  Check(ConvertSidToStringSidW(
            reinterpret_cast<TOKEN_USER *>(data.data())->User.Sid, &text),
        L"无法转换用户标识");
  std::unique_ptr<void, FreeLocal> memory(text);
  return text;
}
void PrivateDirectory(const std::wstring &path) {
  if (!CreateDirectoryW(path.c_str(), nullptr))
    Check(GetLastError() == ERROR_ALREADY_EXISTS, L"无法创建应用请求目录");
  DWORD attr = GetFileAttributesW(path.c_str());
  Check(attr != INVALID_FILE_ATTRIBUTES && (attr & FILE_ATTRIBUTE_DIRECTORY) &&
            !(attr & FILE_ATTRIBUTE_REPARSE_POINT),
        L"请求目录不能是链接或非目录对象");
  std::wstring sddl = L"D:P(A;OICI;FA;;;" + UserSID() + L")";
  PSECURITY_DESCRIPTOR descriptor{};
  Check(ConvertStringSecurityDescriptorToSecurityDescriptorW(
            sddl.c_str(), SDDL_REVISION_1, &descriptor, nullptr),
        L"无法建立用户私有权限");
  std::unique_ptr<void, FreeLocal> memory(descriptor);
  PACL acl{};
  BOOL present{}, defaulted{};
  Check(GetSecurityDescriptorDacl(descriptor, &present, &acl, &defaulted),
        L"无法读取私有权限");
  DWORD err = SetNamedSecurityInfoW(
      const_cast<wchar_t *>(path.c_str()), SE_FILE_OBJECT,
      DACL_SECURITY_INFORMATION | PROTECTED_DACL_SECURITY_INFORMATION, nullptr,
      nullptr, acl, nullptr);
  if (err != ERROR_SUCCESS)
    throw Failure{HRESULT_FROM_WIN32(err), L"无法保护请求目录"};
}
std::string JsonString(const std::wstring &value) {
  int length = WideCharToMultiByte(CP_UTF8, WC_ERR_INVALID_CHARS, value.data(),
                                   static_cast<int>(value.size()), nullptr, 0,
                                   nullptr, nullptr);
  Check(length > 0, L"文件路径包含无法表示的字符");
  std::string utf8(length, '\0');
  Check(WideCharToMultiByte(CP_UTF8, WC_ERR_INVALID_CHARS, value.data(),
                            static_cast<int>(value.size()), utf8.data(), length,
                            nullptr, nullptr) > 0,
        L"无法转换文件路径");
  std::string out = "\"";
  constexpr char hex[] = "0123456789abcdef";
  for (unsigned char c : utf8) {
    if (c == '"' || c == '\\') {
      out += '\\';
      out += static_cast<char>(c);
    } else if (c < 0x20) {
      out += "\\u00";
      out += hex[c >> 4];
      out += hex[c & 15];
    } else {
      out += static_cast<char>(c);
    }
  }
  return out + "\"";
}
void Send(IShellItemArray *items, const std::wstring &receiveDirectory = L"") {
  const bool receive = !receiveDirectory.empty();
  if (!items && !receive)
    throw Failure{E_INVALIDARG, L"没有选中的文件"};
  DWORD count{};
  if (!receive) CheckHR(items->GetCount(&count), L"无法读取所选文件");
  if (!count && !receive)
    throw Failure{E_INVALIDARG, L"没有选中的文件"};
  GUID id{};
  CheckHR(CoCreateGuid(&id), L"无法创建任务编号");
  wchar_t guid[40]{};
  StringFromGUID2(id, guid, 40);
  std::wstring requestID(guid + 1, 36);
  std::transform(requestID.begin(), requestID.end(), requestID.begin(),
                 [](wchar_t c) { return static_cast<wchar_t>(towlower(c)); });
  std::string body =
      "{\"version\":1,\"requestId\":" + JsonString(requestID) + ",\"files\":[";
  for (DWORD i = 0; i < count; ++i) {
    ComPtr<IShellItem> item;
    CheckHR(items->GetItemAt(i, &item), L"无法读取所选项目");
    PWSTR raw{};
    CheckHR(item->GetDisplayName(SIGDN_FILESYSPATH, &raw),
            L"选择包含非文件系统项目，请只选择本地文件");
    std::unique_ptr<wchar_t, decltype(&CoTaskMemFree)> name(raw,
                                                            &CoTaskMemFree);
    if (i)
      body += ",";
    body += JsonString(raw);
  }
  body += "]";
  if (receive) body += ",\"mode\":\"receive\",\"localDirectory\":" + JsonString(receiveDirectory);
  body += "}";
  PWSTR rawRoot{};
  CheckHR(SHGetKnownFolderPath(FOLDERID_LocalAppData, KF_FLAG_CREATE, nullptr,
                               &rawRoot),
          L"无法定位本机应用数据");
  std::unique_ptr<wchar_t, decltype(&CoTaskMemFree)> rootMemory(rawRoot,
                                                                &CoTaskMemFree);
  std::wstring root = std::wstring(rawRoot) + L"\\RemoteSend";
  PrivateDirectory(root);
  std::wstring directory = root + L"\\requests";
  PrivateDirectory(directory);
  std::wstring temporary = directory + L"\\" + requestID + L".tmp";
  std::wstring request = directory + L"\\" + requestID + L".json";
  bool launched = false;
  try {
    {
      Handle file(CreateFileW(temporary.c_str(), GENERIC_WRITE, 0, nullptr,
                              CREATE_NEW, FILE_ATTRIBUTE_TEMPORARY, nullptr));
      Check(file.h != INVALID_HANDLE_VALUE, L"无法写入任务清单");
      size_t offset{};
      while (offset < body.size()) {
        DWORD written{};
        DWORD size = static_cast<DWORD>(
            (std::min)(body.size() - offset, static_cast<size_t>(MAXDWORD)));
        Check(
            WriteFile(file.h, body.data() + offset, size, &written, nullptr) &&
                written > 0,
            L"任务清单写入失败");
        offset += written;
      }
      Check(FlushFileBuffers(file.h), L"任务清单保存失败");
    }
    Check(
        MoveFileExW(temporary.c_str(), request.c_str(), MOVEFILE_WRITE_THROUGH),
        L"任务清单提交失败");
    std::wstring install =
        std::filesystem::path(ModulePath()).parent_path().wstring();
    std::wstring executable = install + L"\\RemoteSend.exe";
    std::wstring command =
        L"\"" + executable + (receive ? L"\" --receive --request \"" : L"\" --send --request \"") + request + L"\"";
    STARTUPINFOW startup{};
    startup.cb = sizeof(startup);
    PROCESS_INFORMATION process{};
    Check(CreateProcessW(executable.c_str(), command.data(), nullptr, nullptr,
                         FALSE, 0, nullptr, install.c_str(), &startup,
                         &process),
          L"发送窗口启动失败，请检查应用安装");
    CloseHandle(process.hThread);
    CloseHandle(process.hProcess);
    launched = true;
  } catch (...) {
    DeleteFileW(temporary.c_str());
    if (!launched)
      DeleteFileW(request.c_str());
    throw;
  }
}
class Command final
    : public RuntimeClass<RuntimeClassFlags<ClassicCom>, IExplorerCommand, IObjectWithSite> {
  CLSID classID;
  ComPtr<IUnknown> site;
  bool receiving() const { return classID == ReceiveCommandID || classID == ClassicReceiveCommandID; }
  std::wstring folder() {
    ComPtr<IServiceProvider> services; if (!site || FAILED(site.As(&services))) return L"";
    ComPtr<IFolderView> folders;
    if(FAILED(services->QueryService(SID_SFolderView,IID_PPV_ARGS(&folders)))) {
      ComPtr<IShellBrowser> browser; if (FAILED(services->QueryService(SID_STopLevelBrowser,IID_PPV_ARGS(&browser)))) return L"";
      ComPtr<IShellView> view; if (FAILED(browser->QueryActiveShellView(&view))) return L"";
      if (FAILED(view.As(&folders))) return L"";
    }
    ComPtr<IShellFolder> shellFolder; if (FAILED(folders->GetFolder(IID_PPV_ARGS(&shellFolder)))) return L"";
    ComPtr<IShellItem> item; if (FAILED(SHGetItemFromObject(shellFolder.Get(),IID_PPV_ARGS(&item)))) return L"";
    PWSTR raw{}; if (FAILED(item->GetDisplayName(SIGDN_FILESYSPATH,&raw))) return L"";
    std::wstring result(raw);CoTaskMemFree(raw);return result;
  }
public:
  IFACEMETHODIMP SetSite(IUnknown *newSite) override { site=newSite; return S_OK; }
  IFACEMETHODIMP GetSite(REFIID iid,void **output) override { return site ? site.CopyTo(iid,output) : E_FAIL; }
  explicit Command(REFCLSID id) : classID(id) { ++objects; }
  ~Command() { --objects; }
  IFACEMETHODIMP GetTitle(IShellItemArray *, LPWSTR *output) override {
    return SHStrDupW(receiving() ? L"从远程服务器获取文件" : L"发送到远程服务器", output);
  }
  IFACEMETHODIMP GetIcon(IShellItemArray *, LPWSTR *output) override {
    try {
      // Rule: 菜单单独使用透明多尺寸图标，避免应用底板压缩小图标的可见面积。
      return SHStrDupW((ModulePath() + (receiving() ? L",-102" : L",-101")).c_str(), output);
    } catch (...) {
      return E_FAIL;
    }
  }
  IFACEMETHODIMP GetToolTip(IShellItemArray *, LPWSTR *output) override {
    return SHStrDupW(receiving() ? L"选择远程文件并获取到当前文件夹" : L"选择服务器并通过 SFTP 发送文件", output);
  }
  IFACEMETHODIMP GetCanonicalName(GUID *output) override {
    if (!output)
      return E_POINTER;
    *output = classID;
    return S_OK;
  }
  IFACEMETHODIMP GetState(IShellItemArray *items, BOOL,
                          EXPCMDSTATE *output) override {
    if (!output)
      return E_POINTER;
    DWORD count{};
    if (receiving()) {
      const bool duplicate = classID == ReceiveCommandID && PreferClassicReceive();
      *output = duplicate || folder().empty() ? ECS_HIDDEN : ECS_ENABLED;
      return S_OK;
    }
    *output = items && SUCCEEDED(items->GetCount(&count)) && count ? ECS_ENABLED
                                                                   : ECS_HIDDEN;
    return S_OK;
  }
  IFACEMETHODIMP Invoke(IShellItemArray *items, IBindCtx *) override {
    try {
      if (receiving()) {
        auto directory=folder();
        if(directory.empty()) throw Failure{E_INVALIDARG,L"无法取得当前文件夹，请在普通文件夹空白处重试"};
        Send(nullptr,directory);
      } else Send(items);
      return S_OK;
    } catch (const Failure &e) {
      MessageBoxW(nullptr, e.message.c_str(), L"发送到远程服务器",
                  MB_OK | MB_ICONERROR);
      return e.hr;
    } catch (...) {
      MessageBoxW(nullptr, L"无法建立发送任务，请检查安装和文件选择",
                  L"发送到远程服务器", MB_OK | MB_ICONERROR);
      return E_FAIL;
    }
  }
  IFACEMETHODIMP GetFlags(EXPCMDFLAGS *output) override {
    if (!output)
      return E_POINTER;
    *output = ECF_DEFAULT;
    return S_OK;
  }
  IFACEMETHODIMP EnumSubCommands(IEnumExplorerCommand **output) override {
    if (output)
      *output = nullptr;
    return E_NOTIMPL;
  }
};
class Factory final
    : public RuntimeClass<RuntimeClassFlags<ClassicCom>, IClassFactory> {
  CLSID classID;
public:
  explicit Factory(REFCLSID id) : classID(id) { ++objects; }
  ~Factory() { --objects; }
  IFACEMETHODIMP CreateInstance(IUnknown *outer, REFIID iid,
                                void **output) override {
    if (!output)
      return E_POINTER;
    *output = nullptr;
    if (outer)
      return CLASS_E_NOAGGREGATION;
    auto command = Make<Command>(classID);
    return command ? command.CopyTo(iid, output) : E_OUTOFMEMORY;
  }
  IFACEMETHODIMP LockServer(BOOL lock) override {
    if (lock)
      ++locks;
    else
      --locks;
    return S_OK;
  }
};
} // namespace
BOOL WINAPI DllMain(HINSTANCE module, DWORD reason, LPVOID) {
  if (reason == DLL_PROCESS_ATTACH) {
    instance = module;
    DisableThreadLibraryCalls(module);
  }
  return TRUE;
}
STDAPI DllGetClassObject(REFCLSID clsid, REFIID iid, void **value) {
  if (!value)
    return E_POINTER;
  *value = nullptr;
  if (clsid != CommandID && clsid != ClassicCommandID && clsid != ReceiveCommandID && clsid != ClassicReceiveCommandID)
    return CLASS_E_CLASSNOTAVAILABLE;
  auto factory = Make<Factory>(clsid);
  return factory ? factory.CopyTo(iid, value) : E_OUTOFMEMORY;
}
STDAPI DllCanUnloadNow() { return objects == 0 && locks == 0 ? S_OK : S_FALSE; }
