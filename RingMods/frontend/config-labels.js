// 只对已核对的文件套用语义，避免把其他模组的同名参数误当成开关或枚举。
const sections = {
  Goblin:'地图显示', Equipment:'装备', 'Key Items':'关键物品', Loot:'战利品', Magic:'魔法与祷告', Quest:'任务', World:'世界标记', Compatibility:'兼容性', 'Menu & Hotkeys':'菜单与快捷键', Debug:'调试',
  overlay:'任务面板',overlay_render:'渲染方式',debugging:'调试',panel:'位置与尺寸',GameMods:'游戏参数',RallyMod:'回血机制',Overlay:'状态显示',Localization:'语言'
}
const labels = {
  spell_wheel_enabled:'法术轮盘',item_wheel_enabled:'道具轮盘',spells_key:'法术按键',quick_items_key:'快捷道具按键',spell_wheel_input_type:'法术轮盘操作',item_wheel_input_type:'道具轮盘操作',scrolling_toggles_wheel:'滚轮切换轮盘',use_item_on_release:'松开时自动使用道具',style:'轮盘样式',highlight_time:'高亮时长（秒）',highlight_expansion:'高亮放大比例',center_on_close:'关闭时鼠标回中',controller_wheel_open_delay:'手柄长按延迟（秒）',switch_instantly:'立即切换选中项',item_names:'名称显示',text_shadows:'文字阴影',font_scale_multiplier:'文字大小倍率',icon_scale_multiplier:'图标大小比例',radius_multiplier:'轮盘半径比例',mouse_min_radius:'鼠标选择阈值',controller_min_radius:'手柄摇杆阈值',await_xinput_hook:'延迟接入手柄输入',force_rgba:'强制使用 RGBA',
  log_enabled:'记录运行日志',toggle_key:'键盘快捷键',toggle_gamepad_combo:'手柄组合键',language:'任务语言',spoiler_safe:'任务引导程度',show_recap:'显示已完成步骤摘要',group_by_region:'按地区分组',filter:'打开时显示',text_scale:'任务文字大小',ui_scale:'界面缩放',renderer:'面板渲染方式',debug_console:'调试控制台',flag_diff:'追踪标记变化',watch_flags:'监视标记',x:'水平位置（像素）',y:'垂直位置（像素）',width:'宽度（像素）',height:'高度（像素）',
  require_map_fragments:'仅显示已取得地图碎片的区域',location_emphasis:'突出当前区域',map_panel_offset_percent:'地图面板偏移（%）',location_emphasis_own_scale:'当前区域标记大小',location_emphasis_other_scale:'其他区域标记大小',location_emphasis_other_fade:'其他区域标记不透明度',location_emphasis_other_cool:'其他区域冷色强度',
  hide_killed_bosses:'隐藏已击败的首领',live_loot_flags:'同步实际拾取状态',live_loot_labels:'同步实际物品名称',live_loot_icons:'同步实际物品图标',anonymous_loot:'隐藏战利品名称与图标',menu_enabled:'启用菜单',menu_render_mode:'菜单渲染模式',ui_language:'界面语言',overlay_font_scale:'菜单文字大小',overlay_opacity:'菜单不透明度',overlay_window_x:'窗口水平中心',overlay_window_y:'窗口顶部位置',overlay_window_w:'窗口宽度（像素）',overlay_window_h:'窗口高度（像素）',enable_toggle_hotkey:'启用切换快捷键',enable_manual_hide:'允许手动隐藏标记',hide_marker_key:'隐藏标记按键',hide_marker_gamepad:'隐藏标记手柄组合键',search_hide_collected:'搜索时隐藏已收集项',hover_info:'显示悬停提示',debug_logging:'调试日志',enable_marker_dump:'启用标记导出',marker_dump_key:'导出标记快捷键',
  equipment_weight_reduction_percent:'装备减重（%）',weapon_requirement_reduction_percent:'装备需求降低（%）',player_speed_increase_percent:'角色速度提升（%）',buff_duration_extend_mode:'增益时长模式',weapon_parry_mode:'格挡模式',enemy_hp_increase_percent:'敌人生命提升（%）',enemy_hp_decrease_percent:'敌人生命降低（%）',damage_multiplier_percent:'伤害倍率（%）',damage_cut_multiplier_percent:'减伤倍率（%）',damage_reduce_multiplier_percent:'伤害减免倍率（%）',damage_taken_multiplier_percent:'受到伤害倍率（%）',stamina_cost_reduction_percent:'精力消耗降低（%）',fp_cost_reduction_percent:'专注值消耗降低（%）',free_purchase:'免费购买',no_crafting_material_cost:'制作不消耗材料',no_upgrade_material_cost:'强化不消耗材料',all_weapons_enchantable:'允许全部武器附魔',all_weapons_ash_of_war_changeable:'允许全部武器更换战灰',no_magic_requirements:'取消魔法需求',all_magic_one_slot:'每个法术只占一格',beast_not_hostile:'野兽不主动攻击',silent_footsteps:'消除脚步声',infinite_consumables:'无限消耗品',infinite_arrows:'无限箭矢',no_rune_loss_on_death:'死亡保留卢恩',no_rune_arc_loss_on_death:'死亡保留卢恩弯弧',no_time_pass_on_death:'死亡不推进时间',attack_life_steal_on_hit:'命中时回复生命',model_scale_uniform:'角色模型缩放',infinite_jump:'无限跳跃',spirit_ashes_anywhere:'随处召唤骨灰',torrent_no_death:'灵马不会死亡',torrent_anywhere:'随处召唤灵马',no_fall_death:'免除坠落死亡',enemy_poise_overlay_enabled:'显示敌人韧性',enemy_resistance_overlay_enabled:'显示敌人抗性',enemy_resistance_bleed_enabled:'显示出血抗性',enemy_resistance_frost_enabled:'显示冻伤抗性',enemy_resistance_rot_enabled:'显示腐败抗性',enemy_resistance_poison_enabled:'显示中毒抗性',enemy_resistance_sleep_enabled:'显示睡眠抗性',enemy_resistance_madness_enabled:'显示发狂抗性',auto_pickup_enabled:'自动拾取',auto_pickup_materials:'拾取素材',auto_pickup_items:'拾取物品',auto_pickup_corpse_loot:'拾取遗体战利品',auto_pickup_lost_runes:'拾回丢失的卢恩',auto_pickup_in_combat:'战斗中拾取',auto_pickup_range_percent:'拾取范围（%）',ng_cycle:'游戏周目',rally_time_seconds:'回血窗口（秒）',rally_hit_reset:'命中重置计时',rally_only_heal:'仅回复生命',rally_exponential_decay:'指数衰减',rally_half_life_seconds:'衰减半衰期（秒）',rally_decay_seconds:'衰减时间（秒）',target_status_debug_logging:'目标状态调试日志',overlay_poise_width_scale:'韧性条宽度倍率',overlay_poise_height_scale:'韧性条高度倍率',overlay_status_width_scale:'状态条宽度倍率',overlay_status_height_scale:'状态条高度倍率',overlay_poise_vertical_offset:'韧性条垂直偏移',overlay_entity_status_vertical_offset:'状态条垂直偏移',overlay_boss_status_gap:'首领状态条间距',debug:'调试模式',
  enabled:'启用镜头调整',search_depth:'搜索深度',wheel_adjust:'滚轮调整距离',remember_adjust:'记住距离调整',wheel_readout:'显示滚轮调整数值',max_distance:'最大镜头距离',rise_speed:'拉远速度',fall_speed:'回近速度',hold_seconds:'保持时间（秒）',vanish_grace:'目标消失宽限时间（秒）',pivot_gain:'镜头支点增益',lock_bonus_max:'锁定额外距离上限',vertical_weight:'高度差权重',distance_smoothing:'距离响应速度',lock_off:'未锁定时也调整镜头',scan_interval_ms:'扫描间隔（毫秒）',far_distance:'远距离阈值',ignore_models:'忽略模型列表',friendly_team:'友方阵营编号',log:'记录日志',verbose:'详细日志',observe_only:'仅观察，不调整',profile:'性能分析',survey:'诊断扫描',survey_span_mb:'扫描范围（MB）',survey_interval_ms:'诊断间隔（毫秒）'
}
const markers = {
  armaments:'武器',armour:'防具',ashes_of_war:'战灰',spirits:'骨灰',talismans:'护符',celestial_dew:'星星泪滴',cookbooks:'制作笔记',crystal_tears:'结晶露滴',great_runes:'大卢恩',imbued_sword_keys:'魔石剑钥匙',larval_tears:'泪滴幼体',lost_ashes:'失力战灰',pots_n_perfumes:'壶与调香瓶',scadutree_fragments:'幽影树碎片',revered_spirit_ashes:'灵灰',spectral_steed_regalia:'灵马鞍具',seeds_tears:'黄金种子与圣杯露滴',whetblades:'砥石刀',ammo:'弹药',bell_bearings:'铃珠',merchant_bell_bearings:'商人铃珠',consumables:'消耗品',greases:'油脂',utilities:'实用道具',stat_boosts:'属性强化道具',crafting_materials:'制作材料',gloveworts:'铃兰',golden_runes:'黄金卢恩',golden_runes_low:'低级黄金卢恩',great_gloveworts:'大朵铃兰',material_nodes:'素材采集点',mp_fingers:'多人联机道具',prattling_pates:'唤声泥颅',gestures:'肢体动作',reusables:'可重复使用道具',smithing_stones:'锻造石',smithing_stones_low:'低级锻造石',smithing_stones_rare:'稀有锻造石',stonesword_keys:'石剑钥匙',throwables:'投掷物',rune_arcs:'卢恩弯弧',dragon_hearts:'龙心脏',incantations:'祷告',memory_stones:'记忆石',prayerbooks:'祷告书',sorceries:'魔法',deathroot:'死根',progression:'任务进度道具',seedbed_curses:'温床的诅咒',bosses:'首领',graces:'赐福',hostile_npc:'敌对角色',strong_enemies:'强敌',imp_statues:'小恶魔像',paintings:'绘画',spirit_springs:'灵魂气流',stakes_of_marika:'玛莉卡楔石',summoning_pools:'召唤池',interactables:'可交互物件',world_maps:'地图碎片',world_maps_ignore_fragments:'始终显示地图碎片位置'
}
const modes = {HOLD:'按住',TOGGLE:'按下切换'}
const options = {
  spell_wheel_input_type:modes,item_wheel_input_type:modes,style:{pretty:'精致',simple:'简洁'},item_names:{show:'全部显示',center:'仅中央选中项',hide:'隐藏'},
  spoiler_safe:{minimal:'最少提示',hints:'适度提示',full:'完整引导'},filter:{inprogress:'进行中',notstarted:'未开始',completed:'已完成',all:'全部',pinned:'已置顶'},renderer:{ingame:'游戏内',window:'独立窗口'},menu_render_mode:{native:'原生菜单',imgui:'覆盖层'},ui_language:{auto:'自动',english:'英语',schinese:'简体中文',tchinese:'繁体中文',korean:'韩语',russian:'俄语',german:'德语',french:'法语',spanish:'西班牙语',vietnamese:'越南语'}
}
const ranges = {controller_min_radius:[0,1],mouse_min_radius:[0,1],text_scale:[0.85,1.5],location_emphasis_other_fade:[0.2,1],location_emphasis_other_cool:[0,1],overlay_opacity:[0.3,1],overlay_window_x:[0,1],overlay_window_y:[0,1]}
const notes = {
  controller_wheel_open_delay:'按住方向键多久后展开轮盘。默认 0.5 秒。',controller_min_radius:'推杆幅度达到此比例才选中。0.65 表示推到 65%。',mouse_min_radius:'相对于轮盘半径的最小移动距离。',switch_instantly:'关闭时，松开轮盘再确认选择。',use_item_on_release:'启用后，松开轮盘会直接使用所选道具。',spells_key:'INGAME 跟随游戏内按键。',quick_items_key:'INGAME 跟随游戏内按键。',toggle_gamepad_combo:'多个按键用 + 连接，none 表示禁用。',ui_scale:'0 自动缩放，手动范围 0.5–2。',map_panel_offset_percent:'0 居中，100 为默认位置。',distance_smoothing:'数值越低越平稳，越高响应越快。',log_enabled:'重启游戏后生效。'
}
const bits = new Set('show_recap group_by_region debug_console flag_diff enabled wheel_adjust remember_adjust wheel_readout lock_off log verbose observe_only profile survey'.split(' '))
const tiers = {bulky:'壮硕',large:'大型',huge:'巨型',colossal:'超巨型',titanic:'特大型'}
const known = new Set(['spellwheel.toml','melina-assist.toml','mapforgoblins.ini','questpath.ini','erdgametools.ini','bettercamera.ini'])
export function describe(file,section,key) {
  const base = file.split(/[\\/]/).pop().toLowerCase()
  const fallback = {group:section||'常规',label:key}
  if (!known.has(base)) return fallback
  let group = Object.hasOwn(sections,section)?sections[section]:fallback.group
  let label = Object.hasOwn(labels,key)?labels[key]:key
  if (base==='mapforgoblins.ini' && key.startsWith('show_') && Object.hasOwn(markers,key.slice(5))) label=markers[key.slice(5)]
  if (base==='bettercamera.ini') {
    const tier=key.match(/^(bulky|large|huge|colossal|titanic)_(multiplier|engage|release)$/)
    if (tier) {
      group='按体型调整'
      label=tiers[tier[1]]+' · '+({multiplier:'距离倍率',engage:'进入距离',release:'退出距离'})[tier[2]]
    } else if (/^(log|verbose|observe_only|profile|survey)/.test(key)) group='诊断'
    else if (/^(max_distance|rise|fall|hold|vanish|pivot|lock|vertical|distance)/.test(key)) group='镜头跟随'
  }
  if (base==='spellwheel.toml') {
    if (/^(controller|mouse|center|scrolling|switch|use_item|spells_key|quick_items|.*input_type)/.test(key)) group='手柄与输入'
    else if (/^(style|highlight|item_names|text_|font_|icon_|radius_)/.test(key)) group='轮盘外观'
    else if (/^(await_|force_)/.test(key)) group='兼容性'
  }
  if (base==='erdgametools.ini' && section==='GameMods') {
    if (key.startsWith('auto_pickup')) group='自动拾取'
    if (/^enemy_(poise|resistance)/.test(key)) group='敌方状态'
  }
  const meta={group,label,bit:bits.has(key),hint:Object.hasOwn(notes,key)?notes[key]:''}
  if (key==='toggle_gamepad_combo' && base==='questpath.ini') meta.hint+=' HOLD_R3 表示长按右摇杆。'
  if (Object.hasOwn(options,key) && (key!=='ui_language'||base==='mapforgoblins.ini')) meta.options=options[key]
  if (Object.hasOwn(ranges,key)) meta.range=ranges[key]
  return meta
}
