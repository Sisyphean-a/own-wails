use eldenring::{cs::*, fd4::FD4TaskData};
use fromsoftware_shared::{task::SharedTaskImpExt, FromStatic, GameVersion, Program, LANG_ID_EN};
use pelite::{pattern, pe64::Pe};
use std::{
    ffi::c_void,
    ptr,
    sync::atomic::{AtomicU64, Ordering::SeqCst},
    time::Duration,
};
use windows_sys::Win32::{
    Foundation::*,
    System::{Memory::*, SystemInformation::GetTickCount64},
};

// V2 与 items_windows.go 共用两个原子字。状态高位表示待执行，低位是截止时间。
#[repr(C)]
struct Slot {
    state: AtomicU64,
    payload: AtomicU64,
}
const PENDING: u64 = 1 << 63;
const RUNNING: u64 = 1;
const CALLED: u64 = 2;
const READY: u64 = 3;
const EXPIRED: u64 = 4;
const UNSUPPORTED: u64 = 5;
const GAME_UNAVAILABLE: u64 = 6;
const SESSION_UNAVAILABLE: u64 = 7;
const ONLINE: u64 = 8;
const TRANSITION: u64 = 9;
const MULTIPLAYER: u64 = 10;
const PLAYER_UNAVAILABLE: u64 = 11;
const ITEMS_UNAVAILABLE: u64 = 12;
const UNKNOWN_ITEM: u64 = 13;
const INVALID_LEVEL: u64 = 14;
const INVALID_REQUEST: u64 = 15;
const PARAMS_UNAVAILABLE: u64 = 16;
const OVER_CAPACITY: u64 = 17;

struct Request {
    item: ItemId,
    quantity: u32,
    level: u32,
}

impl Request {
    fn decode(payload: u64) -> Result<Self, u64> {
        let item = ItemId::try_from(payload as u32).map_err(|_| INVALID_REQUEST)?;
        let quantity = (payload >> 32) as u16 as u32;
        let level = (payload >> 48) as u32;
        if item.param_id() == 0
            || !(1..=999).contains(&quantity)
            || (item.category() != ItemCategory::Goods && quantity != 1)
            || level > 25
            || (item.category() != ItemCategory::Weapon && level != 0)
            || (item.category() == ItemCategory::Weapon && item.param_id() % 100 != 0)
        {
            return Err(INVALID_REQUEST);
        }
        Ok(Self {
            item,
            quantity,
            level,
        })
    }

    fn validate(&self, params: &SoloParamRepository) -> Result<(), u64> {
        // CT 包含当前 regulation.bin 不一定存在的质变和 DLC 行。
        if self.item.category() == ItemCategory::Weapon {
            let weapon = params
                .get::<EquipParamWeapon>(self.item.param_id())
                .ok_or(UNKNOWN_ITEM)?;
            if self.level > 0 {
                let base = u32::try_from(weapon.reinforce_type_id()).map_err(|_| INVALID_LEVEL)?;
                params
                    .get::<ReinforceParamWeapon>(base + self.level)
                    .ok_or(INVALID_LEVEL)?;
            }
        } else if self.item.category() == ItemCategory::Goods {
            let goods = params
                .get::<EquipParamGoods>(self.item.param_id())
                .ok_or(UNKNOWN_ITEM)?;
            // 背包溢出可转入木箱，不能把随身上限当成单次领取上限。
            let capacity = goods.max_num().max(0) as u32 + goods.max_repository_num().max(0) as u32;
            if self.quantity > capacity {
                return Err(OVER_CAPACITY);
            }
        } else {
            params.get_equip_param(self.item).ok_or(UNKNOWN_ITEM)?;
        }
        Ok(())
    }
}

fn process(slot: &Slot, now: impl FnOnce() -> u64, give: impl FnOnce(Request) -> Result<(), u64>) {
    let request = slot.state.load(SeqCst);
    if request & PENDING == 0
        || slot
            .state
            .compare_exchange(request, RUNNING, SeqCst, SeqCst)
            .is_err()
    {
        return;
    }
    let result = if now() >= (request & !PENDING) {
        EXPIRED
    } else {
        match Request::decode(slot.payload.load(SeqCst)).and_then(give) {
            Ok(()) => CALLED,
            Err(reason) => reason,
        }
    };
    slot.state.store(result, SeqCst);
}

type AddItem = unsafe extern "system" fn(*mut MapItemMan, *mut u32, *mut u32, u32);

fn check_session(
    online: bool,
    transitioning: bool,
    lobby: LobbyState,
    protocol: ProtocolState,
) -> Result<(), u64> {
    if online {
        return Err(ONLINE);
    }
    if transitioning {
        return Err(TRANSITION);
    }
    if lobby != LobbyState::None || protocol != ProtocolState::None {
        return Err(MULTIPLAYER);
    }
    Ok(())
}

// 仅在 EventMan 游戏任务内调用；不从 IPC 线程访问角色或背包。
unsafe fn give(add: AddItem, request: Request) -> Result<(), u64> {
    let game = GameMan::instance().map_err(|_| GAME_UNAVAILABLE)?;
    let session = CSSessionManager::instance().map_err(|_| SESSION_UNAVAILABLE)?;
    // simple_loading_screen 只控制加载画面样式，在正常游玩时也可能一直为真。
    check_session(
        game.is_in_online_mode,
        game.warp_requested || game.new_game_plus_requested,
        session.lobby_state,
        session.protocol_state,
    )?;
    WorldChrMan::instance()
        .ok()
        .and_then(|world| world.main_player.as_ref())
        .ok_or(PLAYER_UNAVAILABLE)?;
    request.validate(SoloParamRepository::instance().map_err(|_| PARAMS_UNAVAILABLE)?)?;
    let manager = MapItemMan::instance_mut().map_err(|_| ITEMS_UNAVAILABLE)?;
    // Hexinton v8.0.4 单件物品记录：条目数、道具类别和 ID、数量、默认附加属性。
    let mut items = [0u32; 1024];
    items[..12].copy_from_slice(&[
        1,
        request.item.into_inner() + request.level,
        request.quantity,
        0,
        u32::MAX,
        u32::MAX,
        0,
        u32::MAX,
        u32::MAX,
        u32::MAX,
        0,
        u32::MAX,
    ]);
    let mut output = [0u32; 1024];
    add(manager, items.as_mut_ptr(), output.as_mut_ptr(), 0);
    Ok(())
}

// 在访问游戏单例前，按 SDK 读取当前加载映像的产品、语言与版本。
struct Supported;
impl GameVersion for Supported {
    const NAME: &'static str = "elden ring";
    fn from_lang_version(lang: u16, version: &str) -> Option<Self> {
        (lang == LANG_ID_EN && version == "2.7.2.0").then_some(Self)
    }
}

fn register(slot: &'static Slot) -> Option<()> {
    let exe = Program::current();
    let Program::Mapping(view) = exe else {
        return None;
    };
    Supported::detect(&view).ok()?;
    let tasks = CSTaskImp::wait_for_instance(Duration::from_secs(120)).ok()?;
    let mut matches = [0; 1];
    if !exe.scanner().finds_code(pattern!("40 55 56 57 41 54 41 55 41 56 41 57 48 8d ac 24 70 ff ff ff 48 81 ec 90 01 00 00 48 c7 45 c8 fe ff ff ff 48 89 9c 24 d8 01 00 00 48 8b 05"), &mut matches) { return None; }
    // 仅匹配当前版本唯一的物品接口，不向进程写入指令。
    let add: AddItem = unsafe { std::mem::transmute(exe.rva_to_va(matches[0]).ok()?) };
    let task = tasks.run_recurring(
        move |_: &FD4TaskData| {
            process(
                slot,
                || unsafe { GetTickCount64() },
                |request| unsafe { give(add, request) },
            );
        },
        CSTaskGroupIndex::EventMan,
    );
    // ME3 插件、任务和映射均与游戏进程同寿命。
    std::mem::forget(task);
    Some(())
}

fn init() {
    let Ok(key) = std::env::var("RINGMODS_ITEMS_V2") else {
        return;
    };
    if key.len() != 32 || !key.bytes().all(|b| b.is_ascii_hexdigit()) {
        return;
    }
    let name: Vec<_> = format!("Local\\RingMods.Items.V2.{key}\0")
        .encode_utf16()
        .collect();
    unsafe {
        let mapping = CreateFileMappingW(
            INVALID_HANDLE_VALUE,
            ptr::null(),
            PAGE_READWRITE,
            0,
            size_of::<Slot>() as u32,
            name.as_ptr(),
        );
        if mapping.is_null() {
            return;
        }
        if GetLastError() == ERROR_ALREADY_EXISTS {
            CloseHandle(mapping);
            return;
        }
        let view = MapViewOfFile(mapping, FILE_MAP_WRITE, 0, 0, size_of::<Slot>());
        if view.Value.is_null() {
            CloseHandle(mapping);
            return;
        }
        let slot = &*view.Value.cast::<Slot>();
        slot.state.store(UNSUPPORTED, SeqCst);
        if register(slot).is_some() {
            slot.state.store(READY, SeqCst);
        }
    }
}

#[no_mangle]
pub extern "system" fn DllMain(_: *mut c_void, reason: u32, _: *mut c_void) -> i32 {
    if reason == 1 {
        let _ = std::thread::Builder::new().spawn(init);
    }
    1
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn allows_idle_solo_but_rejects_transitions_and_network_activity() {
        let idle = LobbyState::None;
        let solo = ProtocolState::None;
        assert_eq!(check_session(false, false, idle, solo), Ok(()));
        assert_eq!(check_session(true, false, idle, solo), Err(ONLINE));
        assert_eq!(check_session(false, true, idle, solo), Err(TRANSITION));
        assert_eq!(
            check_session(false, false, LobbyState::Host, solo),
            Err(MULTIPLAYER)
        );
        assert_eq!(
            check_session(false, false, idle, ProtocolState::JoinCheck),
            Err(MULTIPLAYER)
        );
    }

    #[test]
    fn never_replays_or_delivers_expired_requests() {
        let slot = Slot {
            state: AtomicU64::new(PENDING | 42),
            payload: AtomicU64::new(100 << 32 | 0x400000be),
        };
        process(&slot, || 42, |_| panic!());
        assert_eq!(slot.state.load(SeqCst), EXPIRED);
        slot.state.store(PENDING | 43, SeqCst);
        process(
            &slot,
            || 42,
            |r| {
                assert_eq!(
                    (r.item.category(), r.item.param_id(), r.quantity, r.level),
                    (ItemCategory::Goods, 190, 100, 0)
                );
                Ok(())
            },
        );
        process(&slot, || 42, |_| panic!());
        assert_eq!(slot.state.load(SeqCst), CALLED);
        slot.payload.store(1 << 48 | 1 << 32 | 0x400000be, SeqCst);
        slot.state.store(PENDING | 44, SeqCst);
        process(&slot, || 42, |_| panic!());
        assert_eq!(slot.state.load(SeqCst), INVALID_REQUEST);
    }
}
