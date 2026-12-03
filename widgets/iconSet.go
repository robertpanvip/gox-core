//
// 具名矢量图标组件集：把内置 SVG 图标用 GX 语言预制为强类型组件。
// 每个图标 = 一个 SVG 源码常量 + 一个 IconXxx 具名组件，业务侧可直接
//   <IconHouse size="24" tone="blue"/>  或  IconSearch(scene.Props{...})
// 复用 iconFromSVG：SVG 在 host 层解析成 canvas 矢量指令，跨后端一致、放大不失真。
package widgets

import scene "github.com/robertpanvip/gox-core/runtime/scene"

// 内置图标 SVG 源（24×24 网格，Apple SF Symbols 线性风格）。
const (
	// ---- 导航 ----
	svgHouse = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M3 10.5 L12 3 L21 10.5 M5.5 9 L5.5 20 L18.5 20 L18.5 9 M10 20 L10 14 L14 14 L14 20"/></svg>`
	svgChevronLeft = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M15 5 L8 12 L15 19"/></svg>`
	svgChevronRight = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M9 5 L16 12 L9 19"/></svg>`
	svgChevronUp = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M5 15 L12 8 L19 15"/></svg>`
	svgChevronDown = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M5 9 L12 16 L19 9"/></svg>`
	svgExpandAll = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M7 10 L12 5 L17 10"/><path d="M7 14 L12 19 L17 14"/></svg>`
	svgCollapseAll = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M7 5 L12 10 L17 5"/><path d="M7 19 L12 14 L17 19"/></svg>`
	svgLocate = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><line x1="2" x2="5" y1="12" y2="12"/><line x1="19" x2="22" y1="12" y2="12"/><line x1="12" x2="12" y1="2" y2="5"/><line x1="12" x2="12" y1="19" y2="22"/><circle cx="12" cy="12" r="7"/><circle cx="12" cy="12" r="3"/></svg>`
	svgArrowLeft = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M20 12 L4 12 M10 6 L4 12 L10 18"/></svg>`
	svgArrowRight = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M4 12 L20 12 M14 6 L20 12 L14 18"/></svg>`
	svgArrowUp = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M12 20 L12 4 M6 10 L12 4 L18 10"/></svg>`
	svgArrowDown = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M12 4 L12 20 M6 14 L12 20 L18 14"/></svg>`
	// ---- 操作 ----
	svgPlus = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M12 4 L12 20 M4 12 L20 12"/></svg>`
	svgMinus = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M4 12 L20 12"/></svg>`
	svgClose = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M5 5 L19 19 M19 5 L5 19"/></svg>`
	svgCheck = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M4 12 L9 17 L20 6"/></svg>`
	svgEdit = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M4 20 L4 16 L16 4 L20 8 L8 20 L4 20 Z M14 6 L18 10"/></svg>`
	svgTrash = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M4 6 L20 6 M9 6 L9 4 L15 4 L15 6 M6 6 L7 21 L17 21 L18 6 M10 10 L10 17 M14 10 L14 17"/></svg>`
	svgSearch = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><circle cx="10.5" cy="10.5" r="6.5"/><path d="M15.5 15.5 L21 21"/></svg>`
	svgShare = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M12 16 L12 3 M8 7 L12 3 L16 7 M5 13 L5 20 L19 20 L19 13"/></svg>`
	svgDownload = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3 L12 16 M7 11 L12 16 L17 11 M4 20 L20 20"/></svg>`
	svgUpload = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M12 16 L12 3 M7 8 L12 3 L17 8 M4 20 L20 20"/></svg>`
	svgLink = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M10 14 A5 5 0 0 0 17 14 L19 12 A5 5 0 0 0 12 5 L10 7 M14 10 A5 5 0 0 0 7 10 L5 12 A5 5 0 0 0 12 19 L14 17"/></svg>`
	// ---- 媒体 ----
	svgPlay = `<svg viewBox="0 0 24 24"><path fill="currentColor" d="M7 4 L20 12 L7 20 Z"/></svg>`
	svgPause = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-width="3"><path d="M8 4 L8 20 M16 4 L16 20"/></svg>`
	svgCamera = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M3 8 L7 8 L9 5 L15 5 L17 8 L21 8 L21 19 L3 19 Z"/><circle cx="12" cy="13" r="4"/></svg>`
	svgPhoto = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2"/><circle cx="8.5" cy="9.5" r="1.5"/><path d="M21 16 L16 11 L5 21"/></svg>`
	// ---- 对象 ----
	svgPerson = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="8" r="4"/><path d="M4 21 C4 16 8 14 12 14 C16 14 20 16 20 21"/></svg>`
	svgHeart = `<svg viewBox="0 0 24 24"><path fill="currentColor" d="M12 21 C12 21 3 15 3 9 C3 6 5 4 8 4 C10 4 11.5 5.5 12 6.5 C12.5 5.5 14 4 16 4 C19 4 21 6 21 9 C21 15 12 21 12 21 Z"/></svg>`
	svgStar = `<svg viewBox="0 0 24 24"><path fill="currentColor" d="M12 2 L15 9 L22 9.5 L17 14 L18.5 21 L12 17.5 L5.5 21 L7 14 L2 9.5 L9 9 Z"/></svg>`
	svgBell = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M18 8 A6 6 0 0 0 6 8 C6 15 3 17 3 17 L21 17 C21 17 18 15 18 8 Z M10 20 A2 2 0 0 0 14 20"/></svg>`
	svgGear = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M12 2 L12 5 M12 19 L12 22 M4.2 4.2 L6.4 6.4 M17.6 17.6 L19.8 19.8 M2 12 L5 12 M19 12 L22 12 M4.2 19.8 L6.4 17.6 M17.6 6.4 L19.8 4.2"/></svg>`
	svgFolder = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M3 6 L9 6 L11 8 L21 8 L21 19 L3 19 Z"/></svg>`
	svgBookmark = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M6 3 L18 3 L18 21 L12 16 L6 21 Z"/></svg>`
	svgMail = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="5" width="18" height="14" rx="2"/><path d="M3 7 L12 13 L21 7"/></svg>`
	svgLock = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="5" y="10" width="14" height="11" rx="2"/><path d="M8 10 L8 7 A4 4 0 0 1 16 7 L16 10"/></svg>`
	svgCalendar = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="5" width="18" height="16" rx="2"/><path d="M3 10 L21 10 M8 3 L8 7 M16 3 L16 7"/></svg>`
	svgClock = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="M12 7 L12 12 L16 14"/></svg>`
	svgLocation = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M12 22 C12 22 5 15 5 10 A7 7 0 0 1 19 10 C19 15 12 22 12 22 Z"/><circle cx="12" cy="10" r="2.5"/></svg>`
	// ---- 状态 ----
	svgInfo = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="M12 11 L12 17"/><circle cx="12" cy="7.5" r="0.6" fill="currentColor" stroke="none"/></svg>`
	svgWarning = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3 L22 20 L2 20 Z M12 9 L12 14 M12 17 L12 17.2"/></svg>`
	svgCloud = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M7 18 A4 4 0 0 1 7 10 A5 5 0 0 1 17 11 A3.5 3.5 0 0 1 17 18 Z"/></svg>`
	svgSun = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><circle cx="12" cy="12" r="4"/><path d="M12 2 L12 5 M12 19 L12 22 M2 12 L5 12 M19 12 L22 12 M4.9 4.9 L7 7 M17 17 L19.1 19.1 M4.9 19.1 L7 17 M17 7 L19.1 4.9"/></svg>`
	svgMoon = `<svg viewBox="0 0 24 24"><path fill="currentColor" d="M20 14 A8 8 0 1 1 10 4 A6 6 0 0 0 20 14 Z"/></svg>`
	// ---- 视图 ----
	svgGrid = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/></svg>`
	svgList = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M9 6 L20 6 M9 12 L20 12 M9 18 L20 18"/><circle cx="4.5" cy="6" r="1.2" fill="currentColor" stroke="none"/><circle cx="4.5" cy="12" r="1.2" fill="currentColor" stroke="none"/><circle cx="4.5" cy="18" r="1.2" fill="currentColor" stroke="none"/></svg>`
	svgMenu = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M3 6 L21 6 M3 12 L21 12 M3 18 L21 18"/></svg>`
	svgMore = `<svg viewBox="0 0 24 24"><circle cx="5" cy="12" r="1.8" fill="currentColor"/><circle cx="12" cy="12" r="1.8" fill="currentColor"/><circle cx="19" cy="12" r="1.8" fill="currentColor"/></svg>`
	// ---- 可见性 ----
	svgEye = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M2 12 C2 12 5.5 5 12 5 C18.5 5 22 12 22 12 C22 12 18.5 19 12 19 C5.5 19 2 12 2 12 Z"/><circle cx="12" cy="12" r="3"/></svg>`
	svgEyeOff = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M4 4 L20 20"/><path d="M9.9 5.3 A10 10 0 0 1 12 5 C18.5 5 22 12 22 12 C22 12 20.8 14 18.9 15.7 M6.1 6.6 C3.6 8.3 2 12 2 12 C2 12 5.5 19 12 19 C13.6 19 15 18.6 16.2 18.1"/><path d="M10 10 A3 3 0 0 0 14 14"/></svg>`
	// ---- 更多操作 ----
	svgRefresh = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12 A9 9 0 0 1 12 21 A9 9 0 0 1 3 12 A9 9 0 0 1 12 3 C16 3 19 5 20.5 8"/><path d="M20.5 3 L20.5 8 L15.5 8"/></svg>`
	svgFilter = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M3 5 L21 5 L14 13 L14 20 L10 18 L10 13 Z"/></svg>`
	svgSliders = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M4 6 L20 6 M4 12 L20 12 M4 18 L20 18"/><circle cx="9" cy="6" r="2"/><circle cx="15" cy="12" r="2"/><circle cx="8" cy="18" r="2"/></svg>`
	// ---- 通信 ----
	svgPaperclip = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M20 11 L11 20 A5 5 0 0 1 4 13 L14 3 A3.5 3.5 0 0 1 19 8 L9 18 A2 2 0 0 1 6 15"/></svg>`
	svgSend = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M22 2 L11 13 M22 2 L15 22 L11 13 L2 9 Z"/></svg>`
	svgReply = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M9 14 L4 9 L9 4 M4 9 L14 9 C18 9 20 11 20 15 L20 20"/></svg>`
	svgVolume = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M4 9 L8 9 L13 4 L13 20 L8 15 L4 15 Z"/><path d="M17 9 A4 4 0 0 1 17 15 M19.5 6.5 A7.5 7.5 0 0 1 19.5 17.5"/></svg>`
	svgMic = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="9" y="2" width="6" height="12" rx="3"/><path d="M5 11 A7 7 0 0 0 19 11 M12 18 L12 22 M8 22 L16 22"/></svg>`
	// ---- 设备与状态 ----
	svgWifi = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M2 8 A15 15 0 0 1 22 8 M5.5 12 A10 10 0 0 1 18.5 12 M9 16 A5 5 0 0 1 15 16"/><circle cx="12" cy="20" r="1.2" fill="currentColor" stroke="none"/></svg>`
	svgBattery = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="7" width="18" height="10" rx="2"/><path d="M22 10 L22 14"/><path d="M6 10 L6 14 M10 10 L10 14 M14 10 L14 14"/></svg>`
	svgBolt = `<svg viewBox="0 0 24 24"><path fill="currentColor" d="M13 2 L4 14 L11 14 L10 22 L20 9 L13 9 Z"/></svg>`
	svgPower = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M12 3 L12 12 M6.5 6 A8 8 0 1 0 17.5 6"/></svg>`
	svgLogout = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M10 4 L5 4 A2 2 0 0 0 3 6 L3 18 A2 2 0 0 0 5 20 L10 20 M14 16 L18 12 L14 8 M18 12 L8 12"/></svg>`
	svgLogin = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M14 4 L19 4 A2 2 0 0 1 21 6 L21 18 A2 2 0 0 1 19 20 L14 20 M10 8 L6 12 L10 16 M6 12 L16 12"/></svg>`
	// ---- 对象与数据 ----
	svgTag = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M20 13 L13 20 A2 2 0 0 1 10 20 L4 14 A2 2 0 0 1 4 11 L11 4 A2 2 0 0 1 14 4 L20 10 A2 2 0 0 1 20 13 Z"/><circle cx="16" cy="8" r="1.3"/></svg>`
	svgFlag = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M5 21 L5 4 M5 4 L19 4 L16 9 L19 14 L5 14"/></svg>`
	svgDoc = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M6 2 L14 2 L19 7 L19 21 A1 1 0 0 1 18 22 L6 22 A1 1 0 0 1 5 21 L5 3 A1 1 0 0 1 6 2 Z"/><path d="M14 2 L14 7 L19 7 M9 12 L15 12 M9 16 L15 16"/></svg>`
	svgCart = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><circle cx="9" cy="20" r="1.5"/><circle cx="18" cy="20" r="1.5"/><path d="M2 3 L5 3 L8 16 L20 16 L20 6 L6 6"/></svg>`
	svgCard = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="5" width="20" height="14" rx="2.5"/><path d="M2 10 L22 10 M6 15 L10 15"/></svg>`
	svgChart = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M4 20 L4 4 M4 20 L20 20"/><path d="M8 20 L8 12 M13 20 L13 7 M18 20 L18 14"/></svg>`
	svgZoomIn = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><circle cx="10.5" cy="10.5" r="6.5"/><path d="M15.5 15.5 L21 21 M10.5 7.5 L10.5 13.5 M7.5 10.5 L13.5 10.5"/></svg>`
	svgZoomOut = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><circle cx="10.5" cy="10.5" r="6.5"/><path d="M15.5 15.5 L21 21 M7.5 10.5 L13.5 10.5"/></svg>`
	// ---- 表单与编辑 ----
	svgTextField = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="6" width="18" height="12" rx="2"/><path d="M7 10 L7 14 M7 12 L11 12"/></svg>`
	svgTextarea = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2"/><path d="M7 9 L17 9 M7 13 L17 13 M7 17 L13 17"/></svg>`
	svgCheckbox = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="4" width="16" height="16" rx="3"/><path d="M8 12 L11 15 L16 9"/></svg>`
	svgCheckSquare = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="4" width="16" height="16" rx="3"/><path d="M8 12 L11 15 L16 9"/></svg>`
	svgRadio = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor"><circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="4" fill="currentColor" stroke="none"/></svg>`
	svgSelect = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="6" width="18" height="12" rx="2"/><path d="M15 11 L17.5 13.5 L20 11"/></svg>`
	svgStepper = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="7" width="16" height="10" rx="2"/><path d="M14 9.5 L16.5 9.5 M15.25 8.25 L15.25 10.75 M14 14.5 L16.5 14.5"/></svg>`
	svgToggle = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor"><rect x="2" y="7" width="20" height="10" rx="5"/><circle cx="16" cy="12" r="3" fill="currentColor" stroke="none"/></svg>`
	svgSlider = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round"><path d="M4 12 L20 12"/><circle cx="9" cy="12" r="3"/><path d="M9 4 L9 7 M9 17 L9 20"/></svg>`
	svgSidebar = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2"/><path d="M9 4 L9 20 M5.5 8 L6.5 8 M5.5 12 L6.5 12"/></svg>`
	svgTab = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M3 8 A2 2 0 0 1 5 6 L10 6 L12 9 L20 9 A2 2 0 0 1 22 11 L22 18 A2 2 0 0 1 20 20 L5 20 A2 2 0 0 1 3 18 Z"/></svg>`
	svgToolbar = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="5" width="20" height="6" rx="1.5"/><path d="M6 8 L8 8 M11 8 L13 8 M16 8 L18 8"/></svg>`
	svgPencil = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M4 20 L4 16 L16 4 L20 8 L8 20 L4 20 Z M14 6 L18 10"/></svg>`
	svgEraser = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M8 20 L4 16 A2 2 0 0 1 4 13 L13 4 A2 2 0 0 1 16 4 L20 8 A2 2 0 0 1 20 11 L12 20 Z M8 20 L20 20 M9 9 L15 15"/></svg>`
	svgCursor = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M5 3 L5 19 L10 14 L13.5 21 L16.5 19.5 L13 13 L20 12 Z"/></svg>`
	svgCommand = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><path d="M9 7 A2 2 0 1 0 7 5 L7 19 A2 2 0 1 0 9 17 L15 17 A2 2 0 1 0 17 19 L17 5 A2 2 0 1 0 15 7 Z"/></svg>`
	// ---- 文件类型（供文件选择器按扩展名选用）----
	svgFileJava = `<svg viewBox="0 0 24 24"><path fill="#e76f00" d="M11.915 0 11.7.215C9.515 2.4 7.47 6.39 6.046 10.483c-1.064 1.024-3.633 2.81-3.711 3.551-.093.87 1.746 2.611 1.55 3.235-.198.625-1.304 1.408-1.014 1.939.1.188.823.011 1.277-.491a13.389 13.389 0 0 0-.017 2.14c.076.906.27 1.668.643 2.232.372.563.956.911 1.667.911.397 0 .727-.114 1.024-.264.298-.149.571-.33.91-.5.68-.34 1.634-.666 3.53-.604 1.903.062 2.872.39 3.559.704.687.314 1.15.664 1.925.664.767 0 1.395-.336 1.807-.9.412-.563.631-1.33.72-2.24.06-.623.055-1.32 0-2.066.454.45 1.117.604 1.213.424.29-.53-.816-1.314-1.013-1.937-.198-.624 1.642-2.366 1.549-3.236-.08-.748-2.707-2.568-3.748-3.586C16.428 6.374 14.308 2.394 12.13.215zm.175 6.038a2.95 2.95 0 0 1 2.943 2.942 2.95 2.95 0 0 1-2.943 2.943A2.95 2.95 0 0 1 9.148 8.98a2.95 2.95 0 0 1 2.942-2.942zM8.685 7.983a3.515 3.515 0 0 0-.145.997c0 1.951 1.6 3.55 3.55 3.55 1.95 0 3.55-1.598 3.55-3.55 0-.329-.046-.648-.132-.951.334.095.64.208.915.336a42.699 42.699 0 0 1 2.042 5.829c.678 2.545 1.01 4.92.846 6.607-.082.844-.29 1.51-.606 1.94-.315.431-.713.651-1.315.651-.593 0-.932-.27-1.673-.61-.741-.338-1.825-.694-3.792-.758-1.974-.064-3.073.293-3.821.669-.375.188-.659.373-.911.5s-.466.2-.752.2c-.53 0-.876-.209-1.16-.64-.285-.43-.474-1.101-.545-1.948-.141-1.693.176-4.069.823-6.614a43.155 43.155 0 0 1 1.934-5.783c.348-.167.749-.31 1.192-.425zm-3.382 4.362a.216.216 0 0 1 .13.031c-.166.56-.323 1.116-.463 1.665a33.849 33.849 0 0 0-.547 2.555 3.9 3.9 0 0 0-.2-.39c-.58-1.012-.914-1.642-1.16-2.08.315-.24 1.679-1.755 2.24-1.781zm13.394.01c.562.027 1.926 1.543 2.24 1.783-.246.438-.58 1.068-1.16 2.08a4.428 4.428 0 0 0-.163.309 32.354 32.354 0 0 0-.562-2.49 40.579 40.579 0 0 0-.482-1.652.216.216 0 0 1 .127-.03z"/></svg>`
	svgFileMd = `<svg viewBox="0 0 24 24"><path fill="#4a90d9" d="M22.27 19.385H1.73A1.73 1.73 0 010 17.655V6.345a1.73 1.73 0 011.73-1.73h20.54A1.73 1.73 0 0124 6.345v11.308a1.73 1.73 0 01-1.73 1.731zM5.769 15.923v-4.5l2.308 2.885 2.307-2.885v4.5h2.308V8.078h-2.308l-2.307 2.885-2.308-2.885H3.46v7.847zM21.232 12h-2.309V8.077h-2.307V12h-2.308l3.461 4.039z"/></svg>`
	svgFileGo = `<svg viewBox="0 0 24 24"><path fill="#00ADD8" d="M1.811 10.231c-.047 0-.058-.023-.035-.059l.246-.315c.023-.035.081-.058.128-.058h4.172c.046 0 .058.035.035.07l-.199.303c-.023.036-.082.07-.117.07zM.047 11.306c-.047 0-.059-.023-.035-.058l.245-.316c.023-.035.082-.058.129-.058h5.328c.047 0 .07.035.058.07l-.093.28c-.012.047-.058.07-.105.07zm2.828 1.075c-.047 0-.059-.035-.035-.07l.163-.292c.023-.035.07-.07.117-.07h2.337c.047 0 .07.035.07.082l-.023.28c0 .047-.047.082-.082.082zm12.129-2.36c-.736.187-1.239.327-1.963.514-.176.046-.187.058-.34-.117-.174-.199-.303-.327-.548-.444-.737-.362-1.45-.257-2.115.175-.795.514-1.204 1.274-1.192 2.22.011.935.654 1.706 1.577 1.835.795.105 1.46-.175 1.987-.77.105-.13.198-.27.315-.434H10.47c-.245 0-.304-.152-.222-.35.152-.362.432-.97.596-1.274a.315.315 0 01.292-.187h4.253c-.023.316-.023.631-.07.947a4.983 4.983 0 01-.958 2.29c-.841 1.11-1.94 1.8-3.33 1.986-1.145.152-2.209-.07-3.143-.77-.865-.655-1.356-1.52-1.484-2.595-.152-1.274.222-2.419.993-3.424.83-1.086 1.928-1.776 3.272-2.02 1.098-.2 2.15-.07 3.096.571.62.41 1.063.97 1.356 1.648.07.105.023.164-.117.2m3.868 6.461c-1.064-.024-2.034-.328-2.852-1.029a3.665 3.665 0 01-1.262-2.255c-.21-1.32.152-2.489.947-3.529.853-1.122 1.881-1.706 3.272-1.95 1.192-.21 2.314-.095 3.33.595.923.63 1.496 1.484 1.648 2.605.198 1.578-.257 2.863-1.344 3.962-.771.783-1.718 1.273-2.805 1.495-.315.06-.63.07-.934.106zm2.78-4.72c-.011-.153-.011-.27-.034-.387-.21-1.157-1.274-1.81-2.384-1.554-1.087.245-1.788.935-2.045 2.033-.21.912.234 1.835 1.075 2.21.643.28 1.285.244 1.905-.07.923-.48 1.425-1.228 1.484-2.233z"/></svg>`
	svgFileGx = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#7c3aed"/><path d="M9.4 9.4 a2.7 2.7 0 1 0 0 5.2 v-2 h2.1" fill="none" stroke="#fff" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/><path d="M13.2 9.4 l4.2 5.2 M17.4 9.4 l-4.2 5.2" fill="none" stroke="#fff" stroke-width="1.9" stroke-linecap="round"/></svg>`
	svgFilePy = `<svg viewBox="0 0 24 24"><path fill="#3776AB" d="M14.25.18l.9.2.73.26.59.3.45.32.34.34.25.34.16.33.1.3.04.26.02.2-.01.13V8.5l-.05.63-.13.55-.21.46-.26.38-.3.31-.33.25-.35.19-.35.14-.33.1-.3.07-.26.04-.21.02H8.77l-.69.05-.59.14-.5.22-.41.27-.33.32-.27.35-.2.36-.15.37-.1.35-.07.32-.04.27-.02.21v3.06H3.17l-.21-.03-.28-.07-.32-.12-.35-.18-.36-.26-.36-.36-.35-.46-.32-.59-.28-.73-.21-.88-.14-1.05-.05-1.23.06-1.22.16-1.04.24-.87.32-.71.36-.57.4-.44.42-.33.42-.24.4-.16.36-.1.32-.05.24-.01h.16l.06.01h8.16v-.83H6.18l-.01-2.75-.02-.37.05-.34.11-.31.17-.28.25-.26.31-.23.38-.2.44-.18.51-.15.58-.12.64-.1.71-.06.77-.04.84-.02 1.27.05zm-6.3 1.98l-.23.33-.08.41.08.41.23.34.33.22.41.09.41-.09.33-.22.23-.34.08-.41-.08-.41-.23-.33-.33-.22-.41-.09-.41.09zm13.09 3.95l.28.06.32.12.35.18.36.27.36.35.35.47.32.59.28.73.21.88.14 1.04.05 1.23-.06 1.23-.16 1.04-.24.86-.32.71-.36.57-.4.45-.42.33-.42.24-.4.16-.36.09-.32.05-.24.02-.16-.01h-8.22v.82h5.84l.01 2.76.02.36-.05.34-.11.31-.17.29-.25.25-.31.24-.38.2-.44.17-.51.15-.58.13-.64.09-.71.07-.77.04-.84.01-1.27-.04-1.07-.14-.9-.2-.73-.25-.59-.3-.45-.33-.34-.34-.25-.34-.16-.33-.1-.3-.04-.25-.02-.2.01-.13v-5.34l.05-.64.13-.54.21-.46.26-.38.3-.32.33-.24.35-.2.35-.14.33-.1.3-.06.26-.04.21-.02.13-.01h5.84l.69-.05.59-.14.5-.21.41-.28.33-.32.27-.35.2-.36.15-.36.1-.35.07-.32.04-.28.02-.21V6.07h2.09l.14.01zm-6.47 14.25l-.23.33-.08.41.08.41.23.33.33.23.41.08.41-.08.33-.23.23-.33.08-.41-.08-.41-.23-.33-.33-.23-.41-.08-.41.08z"/></svg>`
	svgFileJs = `<svg viewBox="0 0 24 24"><path fill="#F7DF1E" d="M0 0h24v24H0V0zm22.034 18.276c-.175-1.095-.888-2.015-3.003-2.873-.736-.345-1.554-.585-1.797-1.14-.091-.33-.105-.51-.046-.705.15-.646.915-.84 1.515-.66.39.12.75.42.976.9 1.034-.676 1.034-.676 1.755-1.125-.27-.42-.404-.601-.586-.78-.63-.705-1.469-1.065-2.834-1.034l-.705.089c-.676.165-1.32.525-1.71 1.005-1.14 1.291-.811 3.541.569 4.471 1.365 1.02 3.361 1.244 3.616 2.205.24 1.17-.87 1.545-1.966 1.41-.811-.18-1.26-.586-1.755-1.336l-1.83 1.051c.21.48.45.689.81 1.109 1.74 1.756 6.09 1.666 6.871-1.004.029-.09.24-.705.074-1.65l.046.067zm-8.983-7.245h-2.248c0 1.938-.009 3.864-.009 5.805 0 1.232.063 2.363-.138 2.711-.33.689-1.18.601-1.566.48-.396-.196-.597-.466-.83-.855-.063-.105-.11-.196-.127-.196l-1.825 1.125c.305.63.75 1.172 1.324 1.517.855.51 2.004.675 3.207.405.783-.226 1.458-.691 1.811-1.411.51-.93.402-2.07.397-3.346.012-2.054 0-4.109 0-6.179l.004-.056z"/></svg>`
	svgFileTs = `<svg viewBox="0 0 24 24"><path fill="#3178C6" d="M1.125 0C.502 0 0 .502 0 1.125v21.75C0 23.498.502 24 1.125 24h21.75c.623 0 1.125-.502 1.125-1.125V1.125C24 .502 23.498 0 22.875 0zm17.363 9.75c.612 0 1.154.037 1.627.111a6.38 6.38 0 0 1 1.306.34v2.458a3.95 3.95 0 0 0-.643-.361 5.093 5.093 0 0 0-.717-.26 5.453 5.453 0 0 0-1.426-.2c-.3 0-.573.028-.819.086a2.1 2.1 0 0 0-.623.242c-.17.104-.3.229-.393.374a.888.888 0 0 0-.14.49c0 .196.053.373.156.529.104.156.252.304.443.444s.423.276.696.41c.273.135.582.274.926.416.47.197.892.407 1.266.628.374.222.695.473.963.753.268.279.472.598.614.957.142.359.214.776.214 1.253 0 .657-.125 1.21-.373 1.656a3.033 3.033 0 0 1-1.012 1.085 4.38 4.38 0 0 1-1.487.596c-.566.12-1.163.18-1.79.18a9.916 9.916 0 0 1-1.84-.164 5.544 5.544 0 0 1-1.512-.493v-2.63a5.033 5.033 0 0 0 3.237 1.2c.333 0 .624-.03.872-.09.249-.06.456-.144.623-.25.166-.108.29-.234.373-.38a1.023 1.023 0 0 0-.074-1.089 2.12 2.12 0 0 0-.537-.5 5.597 5.597 0 0 0-.807-.444 27.72 27.72 0 0 0-1.007-.436c-.918-.383-1.602-.852-2.053-1.405-.45-.553-.676-1.222-.676-2.005 0-.614.123-1.141.369-1.582.246-.441.58-.804 1.004-1.089a4.494 4.494 0 0 1 1.47-.629 7.536 7.536 0 0 1 1.77-.201zm-15.113.188h9.563v2.166H9.506v9.646H6.789v-9.646H3.375z"/></svg>`
	svgFileJson = `<svg viewBox="0 0 24 24"><path fill="#f5a623" d="M12.043 23.968c.479-.004.953-.029 1.426-.094a11.805 11.805 0 003.146-.863 12.404 12.404 0 003.793-2.542 11.977 11.977 0 002.44-3.427 11.794 11.794 0 001.02-3.476c.149-1.16.135-2.346-.045-3.499a11.96 11.96 0 00-.793-2.788 11.197 11.197 0 00-.854-1.617c-1.168-1.837-2.861-3.314-4.81-4.3a12.835 12.835 0 00-2.172-.87h-.005c.119.063.24.132.345.201.12.074.239.146.351.225a8.93 8.93 0 011.559 1.33c1.063 1.145 1.797 2.548 2.218 4.041.284.982.434 1.998.495 3.017.044.743.044 1.491-.047 2.229-.149 1.27-.554 2.51-1.228 3.596a7.475 7.475 0 01-1.903 2.084c-1.244.928-2.877 1.482-4.436 1.114a3.916 3.916 0 01-.748-.258 4.692 4.692 0 01-.779-.45 6.08 6.08 0 01-1.244-1.105 6.507 6.507 0 01-1.049-1.747 7.366 7.366 0 01-.494-2.54c-.03-1.273.225-2.553.854-3.67a6.43 6.43 0 011.663-1.918c.225-.178.464-.333.704-.479l.016-.007a5.121 5.121 0 00-1.441-.12 4.963 4.963 0 00-1.228.24c-.359.12-.704.27-1.019.45a6.146 6.146 0 00-.733.494c-.211.18-.42.36-.615.555-1.123 1.153-1.768 2.682-2.022 4.256-.15.973-.15 1.96-.091 2.95.105 1.395.391 2.787.945 4.062a8.518 8.518 0 001.348 2.173 8.14 8.14 0 003.132 2.23 7.934 7.934 0 002.113.54c.074.015.149.015.209.015zm-2.934-.398a4.102 4.102 0 01-.45-.228 8.5 8.5 0 01-2.038-1.534c-1.094-1.137-1.827-2.566-2.247-4.08a15.184 15.184 0 01-.495-3.172 12.14 12.14 0 01.046-2.082c.135-1.257.495-2.501 1.124-3.58a6.889 6.889 0 011.783-2.053 6.23 6.23 0 011.633-.9 5.363 5.363 0 013.522-.045c.029 0 .029 0 .045.03.015.015.045.015.06.03.045.016.104.045.165.074.239.12.479.271.704.42a6.294 6.294 0 012.097 2.502c.42.914.615 1.934.631 2.938.014 1.079-.18 2.157-.645 3.146a6.42 6.42 0 01-2.638 2.832c.09.03.18.045.271.075.225.044.449.074.688.074 1.468.045 2.892-.66 3.94-1.647.195-.18.375-.375.54-.585.225-.27.435-.54.614-.823.239-.375.435-.75.614-1.154a8.112 8.112 0 00.509-1.664c.196-1.004.211-2.022.149-3.026-.135-2.022-.673-4.045-1.842-5.724a9.054 9.054 0 00-.555-.719 9.868 9.868 0 00-1.063-1.034 8.477 8.477 0 00-1.363-.915 9.927 9.927 0 00-1.692-.598l-.3-.06c-.209-.03-.42-.044-.634-.06a8.453 8.453 0 00-1.015.016c-.704.045-1.412.16-2.112.337C5.799 1.227 2.863 3.566 1.3 6.67A11.834 11.834 0 00.238 9.801a11.81 11.81 0 00-.104 3.775c.12 1.02.374 2.023.778 2.977.227.57.511 1.124.825 1.648 1.094 1.783 2.683 3.236 4.51 4.24.688.39 1.408.69 2.157.944.226.074.45.15.689.21z"/></svg>`
	svgFileHtml = `<svg viewBox="0 0 24 24"><path fill="#E34F26" d="M1.5 0h21l-1.91 21.563L11.977 24l-8.564-2.438L1.5 0zm7.031 9.75l-.232-2.718 10.059.003.23-2.622L5.412 4.41l.698 8.01h9.126l-.326 3.426-2.91.804-2.955-.81-.188-2.11H6.248l.33 4.171L12 19.351l5.379-1.443.744-8.157H8.531z"/></svg>`
	svgFileCss = `<svg viewBox="0 0 24 24"><path fill="#663399" d="M0 0v20.16A3.84 3.84 0 0 0 3.84 24h16.32A3.84 3.84 0 0 0 24 20.16V3.84A3.84 3.84 0 0 0 20.16 0Zm14.256 13.08c1.56 0 2.28 1.08 2.304 2.64h-1.608c.024-.288-.048-.6-.144-.84-.096-.192-.288-.264-.552-.264-.456 0-.696.264-.696.84-.024.576.288.888.768 1.08.72.288 1.608.744 1.92 1.296q.432.648.432 1.656c0 1.608-.912 2.592-2.496 2.592-1.656 0-2.4-1.032-2.424-2.688h1.68c0 .792.264 1.176.792 1.176.264 0 .456-.072.552-.24.192-.312.24-1.176-.048-1.512-.312-.408-.912-.6-1.32-.816q-.828-.396-1.224-.936c-.24-.36-.36-.888-.36-1.536 0-1.44.936-2.472 2.424-2.448m5.4 0c1.584 0 2.304 1.08 2.328 2.64h-1.608c0-.288-.048-.6-.168-.84-.096-.192-.264-.264-.528-.264-.48 0-.72.264-.72.84s.288.888.792 1.08c.696.288 1.608.744 1.92 1.296.264.432.408.984.408 1.656.024 1.608-.888 2.592-2.472 2.592-1.68 0-2.424-1.056-2.448-2.688h1.68c0 .744.264 1.176.792 1.176.264 0 .456-.072.552-.24.216-.312.264-1.176-.048-1.512-.288-.408-.888-.6-1.32-.816-.552-.264-.96-.576-1.2-.936s-.36-.888-.36-1.536c-.024-1.44.912-2.472 2.4-2.448m-11.031.018c.711-.006 1.419.198 1.839.63.432.432.672 1.128.648 1.992H9.336c.024-.456-.096-.792-.432-.96-.312-.144-.768-.048-.888.24-.12.264-.192.576-.168.864v3.504c0 .744.264 1.128.768 1.128a.65.65 0 0 0 .552-.264c.168-.24.192-.552.168-.84h1.776c.096 1.632-.984 2.712-2.568 2.688-1.536 0-2.496-.864-2.472-2.472v-4.032c0-.816.24-1.44.696-1.848.432-.408 1.146-.624 1.857-.63"/></svg>`
	svgFileRust = `<svg viewBox="0 0 24 24"><path fill="#dea584" d="M23.8346 11.7033l-1.0073-.6236a13.7268 13.7268 0 00-.0283-.2936l.8656-.8069a.3483.3483 0 00-.1154-.578l-1.1066-.414a8.4958 8.4958 0 00-.087-.2856l.6904-.9587a.3462.3462 0 00-.2257-.5446l-1.1663-.1894a9.3574 9.3574 0 00-.1407-.2622l.49-1.0761a.3437.3437 0 00-.0274-.3361.3486.3486 0 00-.3006-.154l-1.1845.0416a6.7444 6.7444 0 00-.1873-.2268l.2723-1.153a.3472.3472 0 00-.417-.4172l-1.1532.2724a14.0183 14.0183 0 00-.2278-.1873l.0415-1.1845a.3442.3442 0 00-.49-.328l-1.076.491c-.0872-.0476-.1742-.0952-.2623-.1407l-.1903-1.1673A.3483.3483 0 0016.256.955l-.9597.6905a8.4867 8.4867 0 00-.2855-.086l-.414-1.1066a.3483.3483 0 00-.5781-.1154l-.8069.8666a9.2936 9.2936 0 00-.2936-.0284L12.2946.1683a.3462.3462 0 00-.5892 0l-.6236 1.0073a13.7383 13.7383 0 00-.2936.0284L9.9803.3374a.3462.3462 0 00-.578.1154l-.4141 1.1065c-.0962.0274-.1903.0567-.2855.086L7.744.955a.3483.3483 0 00-.5447.2258L7.009 2.348a9.3574 9.3574 0 00-.2622.1407l-1.0762-.491a.3462.3462 0 00-.49.328l.0416 1.1845a7.9826 7.9826 0 00-.2278.1873L3.8413 3.425a.3472.3472 0 00-.4171.4171l.2713 1.1531c-.0628.075-.1255.1509-.1863.2268l-1.1845-.0415a.3462.3462 0 00-.328.49l.491 1.0761a9.167 9.167 0 00-.1407.2622l-1.1662.1894a.3483.3483 0 00-.2258.5446l.6904.9587a13.303 13.303 0 00-.087.2855l-1.1065.414a.3483.3483 0 00-.1155.5781l.8656.807a9.2936 9.2936 0 00-.0283.2935l-1.0073.6236a.3442.3442 0 000 .5892l1.0073.6236c.008.0982.0182.1964.0283.2936l-.8656.8079a.3462.3462 0 00.1155.578l1.1065.4141c.0273.0962.0567.1914.087.2855l-.6904.9587a.3452.3452 0 00.2268.5447l1.1662.1893c.0456.088.0922.1751.1408.2622l-.491 1.0762a.3462.3462 0 00.328.49l1.1834-.0415c.0618.0769.1235.1528.1873.2277l-.2713 1.1541a.3462.3462 0 00.4171.4161l1.153-.2713c.075.0638.151.1255.2279.1863l-.0415 1.1845a.3442.3442 0 00.49.327l1.0761-.49c.087.0486.1741.0951.2622.1407l.1903 1.1662a.3483.3483 0 00.5447.2268l.9587-.6904a9.299 9.299 0 00.2855.087l.414 1.1066a.3452.3452 0 00.5781.1154l.8079-.8656c.0972.0111.1954.0203.2936.0294l.6236 1.0073a.3472.3472 0 00.5892 0l.6236-1.0073c.0982-.0091.1964-.0183.2936-.0294l.8069.8656a.3483.3483 0 00.578-.1154l.4141-1.1066a8.4626 8.4626 0 00.2855-.087l.9587.6904a.3452.3452 0 00.5447-.2268l.1903-1.1662c.088-.0456.1751-.0931.2622-.1407l1.0762.49a.3472.3472 0 00.49-.327l-.0415-1.1845a6.7267 6.7267 0 00.2267-.1863l1.1531.2713a.3472.3472 0 00.4171-.416l-.2713-1.1542c.0628-.0749.1255-.1508.1863-.2278l1.1845.0415a.3442.3442 0 00.328-.49l-.49-1.076c.0475-.0872.0951-.1742.1407-.2623l1.1662-.1893a.3483.3483 0 00.2258-.5447l-.6904-.9587.087-.2855 1.1066-.414a.3462.3462 0 00.1154-.5781l-.8656-.8079c.0101-.0972.0202-.1954.0283-.2936l1.0073-.6236a.3442.3442 0 000-.5892zm-6.7413 8.3551a.7138.7138 0 01.2986-1.396.714.714 0 11-.2997 1.396zm-.3422-2.3142a.649.649 0 00-.7715.5l-.3573 1.6685c-1.1035.501-2.3285.7795-3.6193.7795a8.7368 8.7368 0 01-3.6951-.814l-.3574-1.6684a.648.648 0 00-.7714-.499l-1.473.3158a8.7216 8.7216 0 01-.7613-.898h7.1676c.081 0 .1356-.0141.1356-.088v-2.536c0-.074-.0536-.0881-.1356-.0881h-2.0966v-1.6077h2.2677c.2065 0 1.1065.0587 1.394 1.2088.0901.3533.2875 1.5044.4232 1.8729.1346.413.6833 1.2381 1.2685 1.2381h3.5716a.7492.7492 0 00.1296-.0131 8.7874 8.7874 0 01-.8119.9526zM6.8369 20.024a.714.714 0 11-.2997-1.396.714.714 0 01.2997 1.396zM4.1177 8.9972a.7137.7137 0 11-1.304.5791.7137.7137 0 011.304-.579zm-.8352 1.9813l1.5347-.6824a.65.65 0 00.33-.8585l-.3158-.7147h1.2432v5.6025H3.5669a8.7753 8.7753 0 01-.2834-3.348zm6.7343-.5437V8.7836h2.9601c.153 0 1.0792.1772 1.0792.8697 0 .575-.7107.7815-1.2948.7815zm10.7574 1.4862c0 .2187-.008.4363-.0243.651h-.9c-.09 0-.1265.0586-.1265.1477v.413c0 .973-.5487 1.1846-1.0296 1.2382-.4576.0517-.9648-.1913-1.0275-.4717-.2704-1.5186-.7198-1.8436-1.4305-2.4034.8817-.5599 1.799-1.386 1.799-2.4915 0-1.1936-.819-1.9458-1.3769-2.3153-.7825-.5163-1.6491-.6195-1.883-.6195H5.4682a8.7651 8.7651 0 014.907-2.7699l1.0974 1.151a.648.648 0 00.9182.0213l1.227-1.1743a8.7753 8.7753 0 016.0044 4.2762l-.8403 1.8982a.652.652 0 00.33.8585l1.6178.7188c.0283.2875.0425.577.0425.8717zm-9.3006-9.5993a.7128.7128 0 11.984 1.0316.7137.7137 0 01-.984-1.0316zm8.3389 6.71a.7107.7107 0 01.9395-.3625.7137.7137 0 11-.9405.3635z"/></svg>`
	svgFileC = `<svg viewBox="0 0 24 24"><path fill="#659ad2" d="M16.5921 9.1962s-.354-3.298-3.627-3.39c-3.2741-.09-4.9552 2.474-4.9552 6.14 0 3.6651 1.858 6.5972 5.0451 6.5972 3.184 0 3.5381-3.665 3.5381-3.665l6.1041.365s.36 3.31-2.196 5.836c-2.552 2.5241-5.6901 2.9371-7.8762 2.9201-2.19-.017-5.2261.034-8.1602-2.97-2.938-3.0101-3.436-5.9302-3.436-8.8002 0-2.8701.556-6.6702 4.047-9.5502C7.444.72 9.849 0 12.254 0c10.0422 0 10.7172 9.2602 10.7172 9.2602z"/></svg>`
	svgFileShell = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#3aa657"/><path d="M7.5 10 l3 2 -3 2 M12.5 15 h4" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFileSh = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#3aa657"/><path d="M7.5 10 l3 2 -3 2 M12.5 15 h4" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFileImg = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#9c27b0"/><circle cx="9.5" cy="10" r="1.4" fill="#fff"/><path d="M6.5 16 l4 -4 3 3 2 -2 2 3 z" fill="#fff"/></svg>`
	svgFileZip = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#c49000"/><path d="M7.5 9 h9 v7 h-9 z M7.5 11.2 h9 M10.5 9 v7" fill="none" stroke="#fff" stroke-width="1.7" stroke-linejoin="round"/></svg>`
	svgFilePdf = `<svg viewBox="0 0 24 24"><path fill="#ef5350" d="M13 9h5.5L13 3.5zM6 2h8l6 6v12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2m4.93 10.44c.41.9.93 1.64 1.53 2.15l.41.32c-.87.16-2.07.44-3.34.93l-.11.04.5-1.04c.45-.87.78-1.66 1.01-2.4m6.48 3.81c.18-.18.27-.41.28-.66.03-.2-.02-.39-.12-.55-.29-.47-1.04-.69-2.28-.69l-1.29.07-.87-.58c-.63-.52-1.2-1.43-1.6-2.56l.04-.14c.33-1.33.64-2.94-.02-3.6a.85.85 0 0 0-.61-.24h-.24c-.37 0-.7.39-.79.77-.37 1.33-.15 2.06.22 3.27v.01c-.25.88-.57 1.9-1.08 2.93l-.96 1.8-.89.49c-1.2.75-1.77 1.59-1.88 2.12-.04.19-.02.36.05.54l.03.05.48.31.44.11c.81 0 1.73-.95 2.97-3.07l.18-.07c1.03-.33 2.31-.56 4.03-.75 1.03.51 2.24.74 3 .74.44 0 .74-.11.91-.3m-.41-.71.09.11c-.01.1-.04.11-.09.13h-.04l-.19.02c-.46 0-1.17-.19-1.9-.51.09-.1.13-.1.23-.1 1.4 0 1.8.25 1.9.35M7.83 17c-.65 1.19-1.24 1.85-1.69 2 .05-.38.5-1.04 1.21-1.69zm3.02-6.91c-.23-.9-.24-1.63-.07-2.05l.07-.12.15.05c.17.24.19.56.09 1.1l-.03.16-.16.82z"/></svg>`
	svgFileTxt = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#607d8b"/><path d="M8 9 h8 M8 12 h8 M8 15 h5" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round"/></svg>`
	svgFileXml = `<svg viewBox="0 0 24 24"><path fill="#005FAD" d="M4.345 7.053c-.495.02-.44.725-.536 1.081-.157.583-.3 1.325-.347 1.926-.046.585-.008 1.127.066 1.719.058.46.191.767.07.89-.108.11-3.216 2.962-3.466 3.123-.26.169-.08.584.069.817.157.246.23.373.557.33.306-.042.405-.409.583-.606.228-.252 2.421-2.401 2.616-2.401.077.544.367 1.064.67 1.513.15.222.314.439.505.629.175.175.4.317.587.45.44.024.795-.301.35-.67-.17-.14-.735-.971-.927-1.43-.18-.43-.574-1.076-.146-1.428 1.494-1.23 3.72-2.262 4.247-2.313-.257 1.024-1.356 3.048-1.757 4.012-.14.333-.231.732-.185 1.094.055.434.383.774.587.806.417-.023.7-.387.946-.645.343-.357.634-.685.974-1.043.339-.356.672-.731.971-1.07.184-.207.674-.713.963-.713-.11.693-.716 1.552-.839 2.254-.125.716.531 1.596 1.217.956.623-.58 1.255-1.129 1.867-1.72.217-.208.175.037.224.242.05.208.176.91.275 1.1.18.346.496.592.897.598.362.006.727-.161.982-.414.19-.187.513-.699.154-.832-.23-.086-.217-.176-.495-.129-.172.029-.362.074-.507.179-.367-.003-.381-.89-.324-1.161.068-.327.207-.659.185-.998-.026-.418-.478-.69-.582-.72-.156-.076-.253.023-.458.212-.173.161-.363.332-.535.495-.34.322-.768.813-.942.813.305-.705.708-2.652-.643-2.48-.563.071-.95.377-1.394.71-.29.28-.683.641-.936.87-.236.216-.371.404-.496.404.132-.747 1.685-3.167.885-3.853-.158-.136-.313-.325-.515-.349a4.637 4.637 0 0 0-.833.19c-.565.18-2.78 1.28-4.19 2.289-.131.094-.214-.085-.231-.29-.087-1.058.199-2.19.496-3.188.208-.696-.557-1.225-.659-1.249zm18.177.874c-.166.364-.2.894-.248 1.319a24.307 24.307 0 0 0-1.246-.115c.238.296.691.588 1.056.724-.048.366-.434.67-.599 1.021.458-.127.676-.47.989-.821.362.22.791.627 1.26.636-.177-.376-.334-.695-.658-.966.269-.175.717-.362.924-.633-.345-.074-.718-.093-1.052-.015-.258-.284-.3-.772-.426-1.15zm-2.92.079c-.23.02-.613.49-.832.773-.807 1.039-1.542 3.15-1.661 3.542-.363 1.195-.502 2.672.28 3.722.456.612 1.258.66 2.041.434.405-.116.812-.406.95-.723.114-.263.174-.753-.404-.38-.224.145-.634.304-1.37.291-.247-.004-.651-.357-.76-.722-.192-.595-.11-1.393-.11-1.393.167-1.028.642-2.146 1.061-3.076.163-.36.658-1.259.842-1.546 0 0 .239-.373.131-.77-.031-.116-.091-.16-.168-.152zm3.072 2.976c-.12.264-.144.648-.18.956-.274-.031-.63-.066-.904-.083.172.215.501.426.766.525-.034.265-.314.486-.434.741.332-.092.49-.34.717-.596.263.16.575.456.914.462-.127-.273-.242-.504-.477-.701.195-.127.52-.262.67-.46a1.77 1.77 0 0 0-.763-.01c-.187-.206-.217-.56-.309-.834zm-1.123 2.422c-.083.183-.1.449-.125.662a12.6 12.6 0 0 0-.624-.058c.119.148.346.295.53.363-.025.184-.219.336-.301.513.23-.064.339-.236.496-.413.181.11.397.316.632.32-.088-.19-.168-.349-.33-.485.135-.087.36-.181.463-.317a1.22 1.22 0 0 0-.527-.008c-.13-.142-.151-.387-.214-.576z"/></svg>`
	svgFileCsv = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#2e9e5b"/><rect x="7.5" y="9" width="9" height="6.5" rx="1" fill="none" stroke="#fff" stroke-width="1.6"/><path d="M7.5 11.2 h9 M12 9 v6.5" fill="none" stroke="#fff" stroke-width="1.3"/></svg>`
	svgFileDb = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#455a64"/><ellipse cx="12" cy="9.5" rx="4" ry="1.6" fill="#fff"/><path d="M8 9.5 v5.5 a4 1.6 0 0 0 8 0 v-5.5" fill="none" stroke="#fff" stroke-width="1.6"/></svg>`
	svgFileFolder = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#4a90d9"/><path d="M5.5 8 h4 l1.6 2 h7.4 v7 h-13 z" fill="#fff"/></svg>`
	svgFileVue = `<svg viewBox="0 0 24 24"><path fill="#4FC08D" d="M24,1.61H14.06L12,5.16,9.94,1.61H0L12,22.39ZM12,14.08,5.16,2.23H9.59L12,6.41l2.41-4.18h4.43Z"/></svg>`
	svgFilePhp = `<svg viewBox="0 0 24 24"><path fill="#777BB4" d="M7.01 10.207h-.944l-.515 2.648h.838c.556 0 .97-.105 1.242-.314.272-.21.455-.559.55-1.049.092-.47.05-.802-.124-.995-.175-.193-.523-.29-1.047-.29zM12 5.688C5.373 5.688 0 8.514 0 12s5.373 6.313 12 6.313S24 15.486 24 12c0-3.486-5.373-6.312-12-6.312zm-3.26 7.451c-.261.25-.575.438-.917.551-.336.108-.765.164-1.285.164H5.357l-.327 1.681H3.652l1.23-6.326h2.65c.797 0 1.378.209 1.744.628.366.418.476 1.002.33 1.752a2.836 2.836 0 0 1-.305.847c-.143.255-.33.49-.561.703zm4.024.715l.543-2.799c.063-.318.039-.536-.068-.651-.107-.116-.336-.174-.687-.174H11.46l-.704 3.625H9.388l1.23-6.327h1.367l-.327 1.682h1.218c.767 0 1.295.134 1.586.401s.378.7.263 1.299l-.572 2.944h-1.389zm7.597-2.265a2.782 2.782 0 0 1-.305.847c-.143.255-.33.49-.561.703a2.44 2.44 0 0 1-.917.551c-.336.108-.765.164-1.286.164h-1.18l-.327 1.682h-1.378l1.23-6.326h2.649c.797 0 1.378.209 1.744.628.366.417.477 1.001.331 1.751zM17.766 10.207h-.943l-.516 2.648h.838c.557 0 .971-.105 1.242-.314.272-.21.455-.559.551-1.049.092-.47.049-.802-.125-.995s-.524-.29-1.047-.29z"/></svg>`
	svgFileRuby = `<svg viewBox="0 0 24 24"><path fill="#CC342D" d="M20.156.083c3.033.525 3.893 2.598 3.829 4.77L24 4.822 22.635 22.71 4.89 23.926h.016C3.433 23.864.15 23.729 0 19.139l1.645-3 2.819 6.586.503 1.172 2.805-9.144-.03.007.016-.03 9.255 2.956-1.396-5.431-.99-3.9 8.82-.569-.615-.51L16.5 2.114 20.159.073l-.003.01zM0 19.089zM5.13 5.073c3.561-3.533 8.157-5.621 9.922-3.84 1.762 1.777-.105 6.105-3.673 9.636-3.563 3.532-8.103 5.734-9.864 3.957-1.766-1.777.045-6.217 3.612-9.75l.003-.003z"/></svg>`
	svgFileSwift = `<svg viewBox="0 0 24 24"><path fill="#F05138" d="M7.508 0c-.287 0-.573 0-.86.002-.241.002-.483.003-.724.01-.132.003-.263.009-.395.015A9.154 9.154 0 0 0 4.348.15 5.492 5.492 0 0 0 2.85.645 5.04 5.04 0 0 0 .645 2.848c-.245.48-.4.972-.495 1.5-.093.52-.122 1.05-.136 1.576a35.2 35.2 0 0 0-.012.724C0 6.935 0 7.221 0 7.508v8.984c0 .287 0 .575.002.862.002.24.005.481.012.722.014.526.043 1.057.136 1.576.095.528.25 1.02.495 1.5a5.03 5.03 0 0 0 2.205 2.203c.48.244.97.4 1.498.495.52.093 1.05.124 1.576.138.241.007.483.009.724.01.287.002.573.002.86.002h8.984c.287 0 .573 0 .86-.002.241-.001.483-.003.724-.01a10.523 10.523 0 0 0 1.578-.138 5.322 5.322 0 0 0 1.498-.495 5.035 5.035 0 0 0 2.203-2.203c.245-.48.4-.972.495-1.5.093-.52.124-1.05.138-1.576.007-.241.009-.481.01-.722.002-.287.002-.575.002-.862V7.508c0-.287 0-.573-.002-.86a33.662 33.662 0 0 0-.01-.724 10.5 10.5 0 0 0-.138-1.576 5.328 5.328 0 0 0-.495-1.5A5.039 5.039 0 0 0 21.152.645 5.32 5.32 0 0 0 19.654.15a10.493 10.493 0 0 0-1.578-.138 34.98 34.98 0 0 0-.722-.01C17.067 0 16.779 0 16.492 0H7.508zm6.035 3.41c4.114 2.47 6.545 7.162 5.549 11.131-.024.093-.05.181-.076.272l.002.001c2.062 2.538 1.5 5.258 1.236 4.745-1.072-2.086-3.066-1.568-4.088-1.043a6.803 6.803 0 0 1-.281.158l-.02.012-.002.002c-2.115 1.123-4.957 1.205-7.812-.022a12.568 12.568 0 0 1-5.64-4.838c.649.48 1.35.902 2.097 1.252 3.019 1.414 6.051 1.311 8.197-.002C9.651 12.73 7.101 9.67 5.146 7.191a10.628 10.628 0 0 1-1.005-1.384c2.34 2.142 6.038 4.83 7.365 5.576C8.69 8.408 6.208 4.743 6.324 4.86c4.436 4.47 8.528 6.996 8.528 6.996.154.085.27.154.36.213.085-.215.16-.437.224-.668.708-2.588-.09-5.548-1.893-7.992z"/></svg>`
	svgFileKt = `<svg viewBox="0 0 24 24"><path fill="#7F52FF" d="M24 24H0V0h24L12 12Z"/></svg>`
	svgFileDoc = `<svg viewBox="0 0 24 24"><path fill="#01579b" d="M6 2h8l6 6v12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2m7 1.5V9h5.5zM7 13l1.5 7h2l1.5-3 1.5 3h2l1.5-7h1v-2h-4v2h1l-.9 4.2L13 15h-2l-1.1 2.2L9 13h1v-2H6v2z"/></svg>`
	svgFileXls = `<svg viewBox="0 0 24 24"><path fill="#2e7d32" d="M6 2h8l6 6v12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2m7 1.5V9h5.5zM7.5 11l1.6 0 1.4 2.3 1.4-2.3 1.6 0-2.4 3.6 2.4 3.6-1.6 0-1.4-2.3-1.4 2.3-1.6 0 2.4-3.6z"/></svg>`
	svgFilePpt = `<svg viewBox="0 0 24 24"><path fill="#e64a19" d="M6 2h8l6 6v12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2m7 1.5V9h5.5zM8 11v2h1v6H8v1h4v-1h-1v-2h2a3 3 0 0 0 3-3 3 3 0 0 0-3-3zm5 2a1 1 0 0 1 1 1 1 1 0 0 1-1 1h-2v-2z"/></svg>`
	svgFileAudio = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#e91e63"/><circle cx="9" cy="15" r="2" fill="#fff"/><circle cx="15" cy="13.5" r="2" fill="#fff"/><path d="M11 15 V9 l6 -1.5 V13.5" fill="none" stroke="#fff" stroke-width="1.8" stroke-linejoin="round"/></svg>`
	svgFileVideo = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#8e24aa"/><path d="M9 8.5 l7 3.5 -7 3.5 z" fill="#fff"/></svg>`
	svgFileFont = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#455a64"/><path d="M7.5 16 l4.5 -7 4.5 7 M9.2 13 h5.6" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFileBinary = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#546e7a"/><rect x="8" y="8" width="8" height="8" rx="1.6" fill="none" stroke="#fff" stroke-width="1.8"/><path d="M10 11 h4 M10 13 h4" fill="none" stroke="#fff" stroke-width="1.6" stroke-linecap="round"/></svg>`
	svgFileYml = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#cb171e"/><path d="M7.5 9 l4.5 4 4.5 -4 M12 13 v3.5" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFileGit = `<svg viewBox="0 0 24 24"><path fill="#F03C2E" d="M13.09 23.549a1.54 1.54 0 0 1-2.18 0L.451 13.089a1.54 1.54 0 0 1 0-2.179l7.191-7.19 2.733 2.733a1.85 1.85 0 0 0 .964 2.326v6.66a1.849 1.849 0 1 0 1.54 0V8.957l2.508 2.508a1.85 1.85 0 1 0 1.09-1.09l-2.634-2.634a1.85 1.85 0 0 0-2.378-2.377L8.73 2.63 10.91.451a1.54 1.54 0 0 1 2.179 0l10.459 10.46a1.54 1.54 0 0 1 0 2.179z"/></svg>`
	svgFileBook = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#00897b"/><path d="M6.5 9 c2 -1 3.8 -1 5.5 0 v7 c-1.7 -1 -3.5 -1 -5.5 0 z M17.5 9 c-2 -1 -3.8 -1 -5.5 0 v7 c1.7 -1 3.5 -1 5.5 0 z" fill="#fff"/></svg>`
	svgFileDesign = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#7e57c2"/><path d="M12 7.5 l4.5 4.5 -4.5 4.5 -4.5 -4.5 z" fill="#fff"/><circle cx="12" cy="12" r="1.6" fill="#7e57c2"/></svg>`

)

// ---- 导航 ----

// IconHouse house 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconHouse(props scene.Props) *scene.Instance {
	return iconFromSVG(svgHouse, props)
}

// IconChevronLeft chevron-left 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconChevronLeft(props scene.Props) *scene.Instance {
	return iconFromSVG(svgChevronLeft, props)
}

// IconChevronRight chevron-right 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconChevronRight(props scene.Props) *scene.Instance {
	return iconFromSVG(svgChevronRight, props)
}

// IconChevronUp chevron-up 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconChevronUp(props scene.Props) *scene.Instance {
	return iconFromSVG(svgChevronUp, props)
}

// IconChevronDown chevron-down 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconChevronDown(props scene.Props) *scene.Instance {
	return iconFromSVG(svgChevronDown, props)
}

// IconExpandAll expand-all 图标（全部展开：两个 chevron 向外张开）。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconExpandAll(props scene.Props) *scene.Instance {
	return iconFromSVG(svgExpandAll, props)
}

// IconCollapseAll collapse-all 图标（全部折叠：两个 chevron 向中间合拢）。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconCollapseAll(props scene.Props) *scene.Instance {
	return iconFromSVG(svgCollapseAll, props)
}

// IconLocate locate 图标（十字准星定位）。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconLocate(props scene.Props) *scene.Instance {
	return iconFromSVG(svgLocate, props)
}

// IconArrowLeft arrow-left 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconArrowLeft(props scene.Props) *scene.Instance {
	return iconFromSVG(svgArrowLeft, props)
}

// IconArrowRight arrow-right 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconArrowRight(props scene.Props) *scene.Instance {
	return iconFromSVG(svgArrowRight, props)
}

// IconArrowUp arrow-up 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconArrowUp(props scene.Props) *scene.Instance {
	return iconFromSVG(svgArrowUp, props)
}

// IconArrowDown arrow-down 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconArrowDown(props scene.Props) *scene.Instance {
	return iconFromSVG(svgArrowDown, props)
}
// ---- 操作 ----

// IconPlus plus 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconPlus(props scene.Props) *scene.Instance {
	return iconFromSVG(svgPlus, props)
}

// IconMinus minus 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconMinus(props scene.Props) *scene.Instance {
	return iconFromSVG(svgMinus, props)
}

// IconClose close 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconClose(props scene.Props) *scene.Instance {
	return iconFromSVG(svgClose, props)
}

// IconCheck check 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconCheck(props scene.Props) *scene.Instance {
	return iconFromSVG(svgCheck, props)
}

// IconEdit edit 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconEdit(props scene.Props) *scene.Instance {
	return iconFromSVG(svgEdit, props)
}

// IconTrash trash 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconTrash(props scene.Props) *scene.Instance {
	return iconFromSVG(svgTrash, props)
}

// IconSearch search 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconSearch(props scene.Props) *scene.Instance {
	return iconFromSVG(svgSearch, props)
}

// IconShare share 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconShare(props scene.Props) *scene.Instance {
	return iconFromSVG(svgShare, props)
}

// IconDownload download 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconDownload(props scene.Props) *scene.Instance {
	return iconFromSVG(svgDownload, props)
}

// IconUpload upload 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconUpload(props scene.Props) *scene.Instance {
	return iconFromSVG(svgUpload, props)
}

// IconLink link 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconLink(props scene.Props) *scene.Instance {
	return iconFromSVG(svgLink, props)
}
// ---- 媒体 ----

// IconPlay play 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconPlay(props scene.Props) *scene.Instance {
	return iconFromSVG(svgPlay, props)
}

// IconPause pause 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconPause(props scene.Props) *scene.Instance {
	return iconFromSVG(svgPause, props)
}

// IconCamera camera 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconCamera(props scene.Props) *scene.Instance {
	return iconFromSVG(svgCamera, props)
}

// IconPhoto photo 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconPhoto(props scene.Props) *scene.Instance {
	return iconFromSVG(svgPhoto, props)
}
// ---- 对象 ----

// IconPerson person 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconPerson(props scene.Props) *scene.Instance {
	return iconFromSVG(svgPerson, props)
}

// IconHeart heart 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconHeart(props scene.Props) *scene.Instance {
	return iconFromSVG(svgHeart, props)
}

// IconStar star 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconStar(props scene.Props) *scene.Instance {
	return iconFromSVG(svgStar, props)
}

// IconBell bell 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconBell(props scene.Props) *scene.Instance {
	return iconFromSVG(svgBell, props)
}

// IconGear gear 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconGear(props scene.Props) *scene.Instance {
	return iconFromSVG(svgGear, props)
}

// IconFolder folder 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconFolder(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFolder, props)
}

// IconBookmark bookmark 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconBookmark(props scene.Props) *scene.Instance {
	return iconFromSVG(svgBookmark, props)
}

// IconMail mail 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconMail(props scene.Props) *scene.Instance {
	return iconFromSVG(svgMail, props)
}

// IconLock lock 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconLock(props scene.Props) *scene.Instance {
	return iconFromSVG(svgLock, props)
}

// IconCalendar calendar 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconCalendar(props scene.Props) *scene.Instance {
	return iconFromSVG(svgCalendar, props)
}

// IconClock clock 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconClock(props scene.Props) *scene.Instance {
	return iconFromSVG(svgClock, props)
}

// IconLocation location 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconLocation(props scene.Props) *scene.Instance {
	return iconFromSVG(svgLocation, props)
}
// ---- 状态 ----

// IconInfo info 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconInfo(props scene.Props) *scene.Instance {
	return iconFromSVG(svgInfo, props)
}

// IconWarning warning 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconWarning(props scene.Props) *scene.Instance {
	return iconFromSVG(svgWarning, props)
}

// IconCloud cloud 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconCloud(props scene.Props) *scene.Instance {
	return iconFromSVG(svgCloud, props)
}

// IconSun sun 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconSun(props scene.Props) *scene.Instance {
	return iconFromSVG(svgSun, props)
}

// IconMoon moon 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconMoon(props scene.Props) *scene.Instance {
	return iconFromSVG(svgMoon, props)
}
// ---- 视图 ----

// IconGrid grid 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconGrid(props scene.Props) *scene.Instance {
	return iconFromSVG(svgGrid, props)
}

// IconList list 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconList(props scene.Props) *scene.Instance {
	return iconFromSVG(svgList, props)
}

// IconMenu menu 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconMenu(props scene.Props) *scene.Instance {
	return iconFromSVG(svgMenu, props)
}

// IconMore more 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconMore(props scene.Props) *scene.Instance {
	return iconFromSVG(svgMore, props)
}
// ---- 可见性 ----

// IconEye eye 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconEye(props scene.Props) *scene.Instance {
	return iconFromSVG(svgEye, props)
}

// IconEyeOff eye-off 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconEyeOff(props scene.Props) *scene.Instance {
	return iconFromSVG(svgEyeOff, props)
}
// ---- 更多操作 ----

// IconRefresh refresh 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconRefresh(props scene.Props) *scene.Instance {
	return iconFromSVG(svgRefresh, props)
}

// IconFilter filter 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconFilter(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFilter, props)
}

// IconSliders sliders 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconSliders(props scene.Props) *scene.Instance {
	return iconFromSVG(svgSliders, props)
}
// ---- 通信 ----

// IconPaperclip paperclip 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconPaperclip(props scene.Props) *scene.Instance {
	return iconFromSVG(svgPaperclip, props)
}

// IconSend send 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconSend(props scene.Props) *scene.Instance {
	return iconFromSVG(svgSend, props)
}

// IconReply reply 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconReply(props scene.Props) *scene.Instance {
	return iconFromSVG(svgReply, props)
}

// IconVolume volume 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconVolume(props scene.Props) *scene.Instance {
	return iconFromSVG(svgVolume, props)
}

// IconMic mic 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconMic(props scene.Props) *scene.Instance {
	return iconFromSVG(svgMic, props)
}
// ---- 设备与状态 ----

// IconWifi wifi 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconWifi(props scene.Props) *scene.Instance {
	return iconFromSVG(svgWifi, props)
}

// IconBattery battery 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconBattery(props scene.Props) *scene.Instance {
	return iconFromSVG(svgBattery, props)
}

// IconBolt bolt 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconBolt(props scene.Props) *scene.Instance {
	return iconFromSVG(svgBolt, props)
}

// IconPower power 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconPower(props scene.Props) *scene.Instance {
	return iconFromSVG(svgPower, props)
}

// IconLogout logout 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconLogout(props scene.Props) *scene.Instance {
	return iconFromSVG(svgLogout, props)
}

// IconLogin login 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconLogin(props scene.Props) *scene.Instance {
	return iconFromSVG(svgLogin, props)
}
// ---- 对象与数据 ----

// IconTag tag 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconTag(props scene.Props) *scene.Instance {
	return iconFromSVG(svgTag, props)
}

// IconFlag flag 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconFlag(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFlag, props)
}

// IconDoc doc 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconDoc(props scene.Props) *scene.Instance {
	return iconFromSVG(svgDoc, props)
}

// IconCart cart 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconCart(props scene.Props) *scene.Instance {
	return iconFromSVG(svgCart, props)
}

// IconCard card 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconCard(props scene.Props) *scene.Instance {
	return iconFromSVG(svgCard, props)
}

// IconChart chart 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconChart(props scene.Props) *scene.Instance {
	return iconFromSVG(svgChart, props)
}

// IconZoomIn zoom-in 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconZoomIn(props scene.Props) *scene.Instance {
	return iconFromSVG(svgZoomIn, props)
}

// IconZoomOut zoom-out 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconZoomOut(props scene.Props) *scene.Instance {
	return iconFromSVG(svgZoomOut, props)
}
// ---- 表单与编辑 ----

// IconTextField text-field 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconTextField(props scene.Props) *scene.Instance {
	return iconFromSVG(svgTextField, props)
}

// IconTextarea textarea 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconTextarea(props scene.Props) *scene.Instance {
	return iconFromSVG(svgTextarea, props)
}

// IconCheckbox checkbox 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconCheckbox(props scene.Props) *scene.Instance {
	return iconFromSVG(svgCheckbox, props)
}

// IconCheckSquare check-square 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconCheckSquare(props scene.Props) *scene.Instance {
	return iconFromSVG(svgCheckSquare, props)
}

// IconRadio radio 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconRadio(props scene.Props) *scene.Instance {
	return iconFromSVG(svgRadio, props)
}

// IconSelect select 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconSelect(props scene.Props) *scene.Instance {
	return iconFromSVG(svgSelect, props)
}

// IconStepper stepper 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconStepper(props scene.Props) *scene.Instance {
	return iconFromSVG(svgStepper, props)
}

// IconToggle toggle 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconToggle(props scene.Props) *scene.Instance {
	return iconFromSVG(svgToggle, props)
}

// IconSlider slider 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconSlider(props scene.Props) *scene.Instance {
	return iconFromSVG(svgSlider, props)
}

// IconSidebar sidebar 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconSidebar(props scene.Props) *scene.Instance {
	return iconFromSVG(svgSidebar, props)
}

// IconTab tab 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconTab(props scene.Props) *scene.Instance {
	return iconFromSVG(svgTab, props)
}

// IconToolbar toolbar 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconToolbar(props scene.Props) *scene.Instance {
	return iconFromSVG(svgToolbar, props)
}

// IconPencil pencil 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconPencil(props scene.Props) *scene.Instance {
	return iconFromSVG(svgPencil, props)
}

// IconEraser eraser 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconEraser(props scene.Props) *scene.Instance {
	return iconFromSVG(svgEraser, props)
}

// IconCursor cursor 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconCursor(props scene.Props) *scene.Instance {
	return iconFromSVG(svgCursor, props)
}

// IconCommand command 图标。size 默认 20；color/tone 决定颜色；stroke-width 默认 1.8。
 func IconCommand(props scene.Props) *scene.Instance {
	return iconFromSVG(svgCommand, props)
}

// ---- 常用别名组件（复用规范图标 SVG）----

// IconHome 等价于内置图标 house 的具名组件。
 func IconHome(props scene.Props) *scene.Instance {
	return iconFromSVG(svgHouse, props)
}

// IconUser 等价于内置图标 person 的具名组件。
 func IconUser(props scene.Props) *scene.Instance {
	return iconFromSVG(svgPerson, props)
}

// IconSettings 等价于内置图标 gear 的具名组件。
 func IconSettings(props scene.Props) *scene.Instance {
	return iconFromSVG(svgGear, props)
}

// ---- 文件类型具名组件 ----

// IconFileJava file-java 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileJava(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileJava, props)
}

// IconFileMd file-md 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileMd(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileMd, props)
}

// IconFileGo file-go 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileGo(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileGo, props)
}

// IconFileGx file-gx 文件类型图标（gx 源文件，彩色卡片，size 默认 20）。
 func IconFileGx(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileGx, props)
}

// IconFilePy file-py 文件类型图标（彩色卡片，size 默认 20）。
 func IconFilePy(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFilePy, props)
}

// IconFileJs file-js 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileJs(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileJs, props)
}

// IconFileTs file-ts 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileTs(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileTs, props)
}

// IconFileJson file-json 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileJson(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileJson, props)
}

// IconFileHtml file-html 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileHtml(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileHtml, props)
}

// IconFileCss file-css 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileCss(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileCss, props)
}

// IconFileRust file-rust 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileRust(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileRust, props)
}

// IconFileC file-c 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileC(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileC, props)
}

// IconFileShell file-shell 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileShell(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileShell, props)
}

// IconFileSh file-sh 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileSh(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileSh, props)
}

// IconFileImg file-img 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileImg(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileImg, props)
}

// IconFileZip file-zip 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileZip(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileZip, props)
}

// IconFilePdf file-pdf 文件类型图标（彩色卡片，size 默认 20）。
 func IconFilePdf(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFilePdf, props)
}

// IconFileTxt file-txt 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileTxt(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileTxt, props)
}

// IconFileXml file-xml 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileXml(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileXml, props)
}

// IconFileCsv file-csv 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileCsv(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileCsv, props)
}

// IconFileDb file-db 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileDb(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileDb, props)
}

// IconFileFolder file-folder 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileFolder(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileFolder, props)
}

// IconFileVue file-vue 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileVue(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileVue, props)
}

// IconFilePhp file-php 文件类型图标（彩色卡片，size 默认 20）。
 func IconFilePhp(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFilePhp, props)
}

// IconFileRuby file-ruby 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileRuby(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileRuby, props)
}

// IconFileSwift file-swift 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileSwift(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileSwift, props)
}

// IconFileKt file-kt 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileKt(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileKt, props)
}

// IconFileDoc file-doc 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileDoc(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileDoc, props)
}

// IconFileXls file-xls 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileXls(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileXls, props)
}

// IconFilePpt file-ppt 文件类型图标（彩色卡片，size 默认 20）。
 func IconFilePpt(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFilePpt, props)
}

// IconFileAudio file-audio 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileAudio(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileAudio, props)
}

// IconFileVideo file-video 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileVideo(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileVideo, props)
}

// IconFileFont file-font 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileFont(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileFont, props)
}

// IconFileBinary file-binary 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileBinary(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileBinary, props)
}

// IconFileYml file-yml 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileYml(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileYml, props)
}

// IconFileGit file-git 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileGit(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileGit, props)
}

// IconFileBook file-book 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileBook(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileBook, props)
}

// IconFileDesign file-design 文件类型图标（彩色卡片，size 默认 20）。
 func IconFileDesign(props scene.Props) *scene.Instance {
	return iconFromSVG(svgFileDesign, props)
}
