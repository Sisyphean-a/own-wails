#include <filesystem>
#include <iostream>
#include <shlobj.h>
#include <shlwapi.h>
#include <shobjidl.h>
#include <stdexcept>
#include <string>
#include <windows.h>
#include <wrl.h>
#include <xmllite.h>
using Microsoft::WRL::ComPtr;
void CheckAt(HRESULT hr, int line) {
  if (FAILED(hr))
    throw std::runtime_error(
        "COM operation failed at line " + std::to_string(line) +
        ": HRESULT=" + std::to_string(static_cast<unsigned long>(hr)));
}
#define Check(hr) CheckAt((hr), __LINE__)
struct Library {
  HMODULE value;
  ~Library() {
    if (value)
      FreeLibrary(value);
  }
};
struct COM {
  COM() { Check(CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED)); }
  ~COM() { CoUninitialize(); }
};
std::wstring Attribute(IXmlReader *reader, const wchar_t *name) {
  Check(reader->MoveToAttributeByName(name, nullptr));
  const wchar_t *value{};
  UINT size{};
  Check(reader->GetValue(&value, &size));
  std::wstring result(value, size);
  Check(reader->MoveToElement());
  return result;
}
// Rule: 仅重定向测试进程的 HKCU，不读写测试机实际的菜单注册。
class MenuRegistry {
  HKEY key{};
  std::wstring path;
public:
  MenuRegistry() {
    GUID id{};
    Check(CoCreateGuid(&id));
    wchar_t name[39]{};
    StringFromGUID2(id, name, 39);
    path = std::wstring(L"Software\\RemoteSend\\ShellTests\\") + name;
    Check(HRESULT_FROM_WIN32(RegCreateKeyExW(HKEY_CURRENT_USER, path.c_str(), 0, nullptr,
          REG_OPTION_VOLATILE, KEY_ALL_ACCESS, nullptr, &key, nullptr)));
    auto result = RegOverridePredefKey(HKEY_CURRENT_USER, key);
    if (result != ERROR_SUCCESS) {
      RegCloseKey(key);
      RegDeleteTreeW(HKEY_CURRENT_USER, path.c_str());
      Check(HRESULT_FROM_WIN32(result));
    }
  }
  ~MenuRegistry() {
    RegOverridePredefKey(HKEY_CURRENT_USER, nullptr);
    RegCloseKey(key);
    RegDeleteTreeW(HKEY_CURRENT_USER, path.c_str());
  }
  void Set(const wchar_t *subkey, const wchar_t *name, const std::wstring &value) {
    HKEY entry{};
    Check(HRESULT_FROM_WIN32(RegCreateKeyExW(key, subkey, 0, nullptr,
          REG_OPTION_VOLATILE, KEY_SET_VALUE, nullptr, &entry, nullptr)));
    const auto result = RegSetValueExW(entry, name, 0, REG_SZ,
          reinterpret_cast<const BYTE *>(value.c_str()),
          static_cast<DWORD>((value.size() + 1) * sizeof(wchar_t)));
    RegCloseKey(entry);
    Check(HRESULT_FROM_WIN32(result));
  }
};
class FolderSite final : public Microsoft::WRL::RuntimeClass<Microsoft::WRL::RuntimeClassFlags<Microsoft::WRL::ClassicCom>, IServiceProvider> {
  ComPtr<IFolderView> folders;
public:
  explicit FolderSite(IFolderView *view):folders(view){}
  IFACEMETHODIMP QueryService(REFGUID service,REFIID iid,void **output) override {
    if(service!=SID_SFolderView){*output=nullptr;return E_NOINTERFACE;}
    return folders.CopyTo(iid,output);
  }
};
int wmain(int argc, wchar_t **argv) {
  try {
    if (argc != 3)
      throw std::runtime_error("DLL and manifest paths required");
    COM com;
    ComPtr<IStream> stream;
    Check(SHCreateStreamOnFileEx(argv[2], STGM_READ | STGM_SHARE_DENY_WRITE,
                                 FILE_ATTRIBUTE_NORMAL, FALSE, nullptr,
                                 &stream));
    ComPtr<IXmlReader> reader;
    Check(CreateXmlReader(IID_PPV_ARGS(&reader), nullptr));
    Check(reader->SetProperty(XmlReaderProperty_DtdProcessing,
                              DtdProcessing_Prohibit));
    Check(reader->SetInput(stream.Get()));
    CLSID classID{}, verbID{};
    bool hasClass = false, hasVerb = false, hasReceiveClass = false, hasReceiveVerb = false;
    std::wstring itemType;
    XmlNodeType type{};
    while (reader->Read(&type) == S_OK) {
      if (type != XmlNodeType_Element)
        continue;
      const wchar_t *name{};
      Check(reader->GetLocalName(&name, nullptr));
      if(std::wstring(name)==L"ItemType") itemType=Attribute(reader.Get(),L"Type");
      if (std::wstring(name) == L"Class") {
        auto id = Attribute(reader.Get(), L"Id");
        if(id==L"F1560FB4-5BF1-43BF-9E5B-76A94AC3805E") hasReceiveClass=true;
        if(id!=L"8A4C8442-356C-4EBB-B811-219944210461") continue;
        // Rule: manifest 的 GUID 不带括号，COM 字符串解析需要括号。
        Check(CLSIDFromString((L"{" + id + L"}").c_str(), &classID));
        hasClass = true;
      }
      if (std::wstring(name) == L"Verb") {
        auto id = Attribute(reader.Get(), L"Clsid");
        if(id==L"F1560FB4-5BF1-43BF-9E5B-76A94AC3805E" && itemType==L"Directory\\Background") hasReceiveVerb=true;
        if(id!=L"8A4C8442-356C-4EBB-B811-219944210461") continue;
        Check(CLSIDFromString((L"{" + id + L"}").c_str(), &verbID));
        hasVerb = true;
      }
    }
    if (!hasClass || !hasVerb || !hasReceiveClass || !hasReceiveVerb || classID != verbID)
      throw std::runtime_error("manifest COM/verb CLSIDs differ");
    Library library{LoadLibraryExW(argv[1], nullptr,
                                   LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR |
                                       LOAD_LIBRARY_SEARCH_DEFAULT_DIRS)};
    if (!library.value)
      throw std::runtime_error("DLL load failed");
    using GetClass = HRESULT(WINAPI *)(REFCLSID, REFIID, void **);
    using CanUnload = HRESULT(WINAPI *)();
    auto getClass = reinterpret_cast<GetClass>(
        GetProcAddress(library.value, "DllGetClassObject"));
    auto canUnload = reinterpret_cast<CanUnload>(
        GetProcAddress(library.value, "DllCanUnloadNow"));
    if (!getClass || !canUnload || canUnload() != S_OK)
      throw std::runtime_error("invalid COM exports");
    CLSID classicID{};
    Check(CLSIDFromString(L"{E55B32AD-9765-45EC-9831-55095C12CFB9}", &classicID));
    for (const auto &id : {classID, classicID}) {
      ComPtr<IClassFactory> factory;
      Check(getClass(id, IID_PPV_ARGS(&factory)));
      ComPtr<IExplorerCommand> command;
      Check(factory->CreateInstance(nullptr, IID_PPV_ARGS(&command)));
      CLSID canonical{};
      Check(command->GetCanonicalName(&canonical));
      if (canonical != id)
        throw std::runtime_error("canonical CLSID differs");
      if (canUnload() != S_FALSE)
        throw std::runtime_error("live COM object can be unloaded");
      PWSTR title{};
      Check(command->GetTitle(nullptr, &title));
      bool nonempty = title && *title;
      CoTaskMemFree(title);
      if (!nonempty)
        throw std::runtime_error("missing menu title");
      EXPCMDSTATE state{};
      Check(command->GetState(nullptr, FALSE, &state));
      if (state != ECS_HIDDEN)
        throw std::runtime_error("empty selection enabled");
      PIDLIST_ABSOLUTE first{}, second{};
      auto firstPath = std::filesystem::path(argv[1])
                           .lexically_normal()
                           .make_preferred()
                           .wstring();
      auto secondPath = std::filesystem::path(argv[2])
                            .lexically_normal()
                            .make_preferred()
                            .wstring();
      Check(SHParseDisplayName(firstPath.c_str(), nullptr, &first, 0, nullptr));
      Check(
          SHParseDisplayName(secondPath.c_str(), nullptr, &second, 0, nullptr));
      PCIDLIST_ABSOLUTE selected[] = {first, second};
      ComPtr<IShellItemArray> items;
      auto hr = SHCreateShellItemArrayFromIDLists(2, selected, &items);
      CoTaskMemFree(first);
      CoTaskMemFree(second);
      Check(hr);
      Check(command->GetState(items.Get(), FALSE, &state));
      if (state != ECS_ENABLED)
        throw std::runtime_error("multi selection disabled");
      EXPCMDFLAGS flags{};
      Check(command->GetFlags(&flags));
      if (flags & ECF_HASSUBCOMMANDS)
        throw std::runtime_error("unexpected submenu");
    }
    for(const auto *id:{L"{F1560FB4-5BF1-43BF-9E5B-76A94AC3805E}",L"{322E4C39-BC57-4384-976E-564AC983D5B1}"}) {
      CLSID receiveID{};Check(CLSIDFromString(id,&receiveID));
      ComPtr<IClassFactory> factory;Check(getClass(receiveID,IID_PPV_ARGS(&factory)));
      ComPtr<IExplorerCommand> command;Check(factory->CreateInstance(nullptr,IID_PPV_ARGS(&command)));
      ComPtr<IObjectWithSite> site;Check(command.As(&site));
      Check(site->SetSite(nullptr));
      EXPCMDSTATE state{};Check(command->GetState(nullptr,FALSE,&state));
      if(state!=ECS_HIDDEN)throw std::runtime_error("receive without folder site enabled");
      ComPtr<IShellFolder> desktop,folder;Check(SHGetDesktopFolder(&desktop));
      PIDLIST_ABSOLUTE folderID{};
      auto directory=std::filesystem::absolute(std::filesystem::path(argv[1])).parent_path().lexically_normal().make_preferred().wstring();
      Check(SHParseDisplayName(directory.c_str(),nullptr,&folderID,0,nullptr));
      auto bindResult=desktop->BindToObject(folderID,nullptr,IID_PPV_ARGS(&folder));CoTaskMemFree(folderID);Check(bindResult);
      SFV_CREATE create{};create.cbSize=sizeof(create);create.pshf=folder.Get();
      ComPtr<IShellView> view;Check(SHCreateShellFolderView(&create,&view));
      ComPtr<IFolderView> folderView;Check(view.As(&folderView));
      auto folderSite=Microsoft::WRL::Make<FolderSite>(folderView.Get());
      Check(site->SetSite(folderSite.Get()));
      {
        MenuRegistry registry;
        const auto *verb = L"Software\\Classes\\Directory\\Background\\shell\\RemoteSendReceiveFile";
        const auto *inproc = L"Software\\Classes\\CLSID\\{322E4C39-BC57-4384-976E-564AC983D5B1}\\InprocServer32";
        const auto *overrideKey = L"Software\\Classes\\CLSID\\{86ca1aa0-34aa-4e8b-a509-50c905bae2a2}\\InprocServer32";
        const bool packaged = std::wstring(id) == L"{F1560FB4-5BF1-43BF-9E5B-76A94AC3805E}";
        const auto expectState = [&](EXPCMDSTATE expected, const char *message) {
          Check(command->GetState(nullptr, FALSE, &state));
          if (state != expected) throw std::runtime_error(message);
        };
        registry.Set(verb, L"RemoteSendOwner", L"RemoteSend.PortableIntegration.v1");
        registry.Set(verb, L"ExplorerCommandHandler", L"{322E4C39-BC57-4384-976E-564AC983D5B1}");
        registry.Set(inproc, nullptr, std::filesystem::absolute(argv[1]).make_preferred().wstring());
        expectState(ECS_ENABLED, "default menu should keep the receive command");
        registry.Set(overrideKey, nullptr, L"nonempty");
        expectState(ECS_ENABLED, "unrecognized override should keep the receive command");
        registry.Set(inproc, nullptr, L"missing.dll");
        registry.Set(overrideKey, nullptr, L"");
        expectState(ECS_ENABLED, "invalid classic registration should not hide the receive command");
        registry.Set(inproc, nullptr, std::filesystem::absolute(argv[1]).make_preferred().wstring());
        expectState(packaged ? ECS_HIDDEN : ECS_ENABLED, "forced classic menu must show only the classic receive command");
      }
      Check(site->SetSite(nullptr));
      PWSTR title{};Check(command->GetTitle(nullptr,&title));
      bool correct=title && std::wstring(title)==L"从远程服务器获取文件";CoTaskMemFree(title);
      if(!correct)throw std::runtime_error("missing receive command title");
    }
    if (canUnload() != S_OK)
      throw std::runtime_error("COM objects not released");
    std::cout
        << "COM ABI, manifest identity, multi-selection and release: PASS\n";
    return 0;
  } catch (const std::exception &e) {
    std::cerr << e.what() << "\n";
    return 1;
  }
}
