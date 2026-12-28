/** Defaults captured from DockTer 1.0.2.37 (with DockWer branding). */
export const REAL_DASHBOARD = {
  background_blur: 0,
  card_background_color: { a: 0.42, b: 42, g: 42, r: 42 },
  card_blur: 20,
  card_border_width: 0,
  card_logo_border_radius: 12,
  card_logo_border_radius_mobile: 12,
  card_logo_shape: 'circle',
  card_logo_shape_mobile: 'circle',
  card_title_color: '#ffffff',
  card_title_font_weight: '600',
  card_title_show: true,
  current_card_type: '',
  dockter_host: null,
  global_title_color: null,
  global_title_color_enabled: false,
  global_title_color_enabled_mobile: false,
  global_title_color_mobile: null,
  group_card_bottom_margin: 25,
  group_card_display_mode_mobile: 'card',
  group_title_color: '#ffffff',
  mobile_background_name: null,
  mobile_recent_background_images: [],
  motto_style: { color: '#ffffff', fontFamily: 'inherit', fontSize: 32, fontWeight: '600', lineHeight: 1.4 },
  motto_text: '',
  motto_text_list: [],
  navigation_mode: 'sidebar',
  new_container_default_group: null,
  new_container_position: 'first',
  new_container_show_on_homepage: true,
  new_custom_card_position: 'first',
  page_max_width: 1280,
  pc_background_name: null,
  pc_recent_background_images: [],
  scroll_mode: 'card',
  show_container_status: true,
  show_motto: true,
  show_motto_view: false,
  show_system_status: true,
  show_time: true,
  sidebar_auto_hide: false,
  time_style: {
    dateColor: '#ffffff', dateFontFamily: 'inherit', dateFontSize: 16, dateFontWeight: '500',
    showSeconds: false, timeColor: '#ffffff', timeFontFamily: 'monospace', timeFontSize: 28, timeFontWeight: '600',
  },
  video_playback_rate: 0.5,
};

export const REAL_SETTINGS = {
  theme: 'dark',
  page_settings: { page_favicon: null, page_title: 'DockWer' },
  dashboard: REAL_DASHBOARD,
  notify_config: {
    telegram: { agent_offline_grace_count: 3, agent_status: false, bot_token: '', chat_id: '', initialize_success: true, switch: false, user_id: '' },
    wechat: { access_token: null, appid: null, appsecret: null, corpid: null, encoding_aeskey: null, proxy_url: 'https://qyapi.weixin.qq.com', switch: false, user_id: '' },
  },
  docker_bot_settings: {
    auto_update_containers: [], auto_update_cron: '', auto_update_max_polling_count: 20,
    auto_update_notify: true, auto_update_progress_interval: 3, auto_update_progress_report: true,
    container_name_mapping: '', update_notification_containers: [], update_notification_cron: '',
    update_notification_enabled: false,
  },
  docker_settings: {
    compose_filename: 'compose.yaml', compose_rebuild_pull_images: false, container_base_url: '',
    docker_stack_directory: '', extend_stack_dirs: [], host_stack_dir: '', self_container: '',
    skip_update_check_containers: '', update_check_cron: '30 * * * *',
  },
  agent_settings: { blur_address: true },
  favorite_directory: [],
  file_manager_settings: { show_hidden_files: false, default_dir: '' },
  global_settings: { api_token: 'dockter', debug_mode: false, http_proxy: '' },
  network_detection: { force_network_mode: 'auto', internal_domains: '' },
  search_engines_settings: {
    default_search_engine_id: '550e8400-e29b-41d4-a716-446655440001',
    search_engines: [],
    search_open_in_new_tab: false,
    show_search_box: true,
    show_search_box_in_mobile: false,
  },
  search_engines: {
    default_search_engine_id: '550e8400-e29b-41d4-a716-446655440001',
    search_engines: [],
    search_open_in_new_tab: false,
    show_search_box: true,
    show_search_box_in_mobile: false,
  },
  license: '',
};

const clone = (v) => JSON.parse(JSON.stringify(v));

export function initializeRealState(store, { fileRoot } = {}) {
  const state = store.state;
  if (state._runtime !== 'real') {
    state.containers = [];
    state.customCards = [];
    state.projects = [];
    state.images = [];
    state.networks = [];
    state.volumes = [];
    state.agents = [];
    state.pinnedContainers = [];
    state.pinnedCompose = [];
    state.groups = [{ id: 1, group_name: '默认分组', priority: 1, icon: '', icon_color: '', hidden: false }];
    state.settings = clone(REAL_SETTINGS);
    state.configs = { network_detection: { ...clone(REAL_SETTINGS.network_detection) } };
    state.composeIcons = {};
    state.currentBackground = { desktop: null, mobile: null };
    state.logs = [];
    state._runtime = 'real';
    state.publicEnv = '';
  }
  // Merge newly added defaults without overwriting saved user choices.
  const mergeDefaults = (target, defaults) => {
    for (const [k, v] of Object.entries(defaults)) {
      if (target[k] === undefined) target[k] = clone(v);
      else if (v && typeof v === 'object' && !Array.isArray(v) && target[k] && typeof target[k] === 'object' && !Array.isArray(target[k])) mergeDefaults(target[k], v);
    }
  };
  mergeDefaults(state.settings, REAL_SETTINGS);
  state.settings.search_engines = state.settings.search_engines_settings;
  state.configs ||= {};
  state.configs.network_detection ||= clone(state.settings.network_detection);
  state.composeIcons ||= {};
  state.groups = Array.isArray(state.groups) && state.groups.length ? state.groups : [{ id: 1, group_name: '默认分组', priority: 1, icon: '', icon_color: '', hidden: false }];
  if (!state.settings.file_manager_settings.default_dir && fileRoot) state.settings.file_manager_settings.default_dir = fileRoot.replace(/\\/g, '/');
  store.save();
}
