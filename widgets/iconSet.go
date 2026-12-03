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
	svgFileJava = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#e76f00"/><path d="M7.5 9.5 h8 v3.5 a4 4 0 0 1 -8 0 z M15.5 10 h1.1 a1.6 1.6 0 0 1 0 3.2 h-1.1" fill="#fff"/></svg>`
	svgFileMd = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#4a90d9"/><path d="M7 16 V8.5 l5 5 5 -5 V16" fill="none" stroke="#fff" stroke-width="2" stroke-linejoin="round"/></svg>`
	svgFileGo = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#00add8"/><path d="M9.8 9.4 a2.7 2.7 0 1 0 0 5.2 v-2 h2.2" fill="none" stroke="#fff" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/><ellipse cx="15.3" cy="12" rx="2.3" ry="2.9" fill="none" stroke="#fff" stroke-width="1.9"/></svg>`
	svgFileGx = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#7c3aed"/><path d="M9.4 9.4 a2.7 2.7 0 1 0 0 5.2 v-2 h2.1" fill="none" stroke="#fff" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/><path d="M13.2 9.4 l4.2 5.2 M17.4 9.4 l-4.2 5.2" fill="none" stroke="#fff" stroke-width="1.9" stroke-linecap="round"/></svg>`
	svgFilePy = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#3776ab"/><path d="M14 8.5 c-4.5 0 -4.5 3.5 -1 3.5 h1 c3.5 0 3.5 3.5 -1 3.5 h-3" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round"/><circle cx="10" cy="9.6" r="0.9" fill="#fff"/><circle cx="14" cy="15" r="0.9" fill="#fff"/></svg>`
	svgFileJs = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#f0c800"/><path d="M13.5 8.5 v5 a2.3 2.3 0 1 1 -3.2 0" fill="none" stroke="#2b2b2b" stroke-width="2.2" stroke-linecap="round"/><path d="M16 8.5 h-2.4 v5.2" fill="none" stroke="#2b2b2b" stroke-width="2.2" stroke-linecap="round"/></svg>`
	svgFileTs = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#3178c6"/><path d="M7.5 9 h9 M12 9 v7" fill="none" stroke="#fff" stroke-width="2.2" stroke-linecap="round"/></svg>`
	svgFileJson = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#f5a623"/><path d="M10.6 8.5 c-2 0 -1.6 2 -1.6 3.5 s-0.4 3.5 -1.6 3.5 M13.4 8.5 c2 0 1.6 2 1.6 3.5 s0.4 3.5 1.6 3.5" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round"/></svg>`
	svgFileHtml = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#e34f26"/><path d="M10 10 l-3 2 3 2 M14 10 l3 2 -3 2" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFileCss = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#1572b6"/><path d="M10 9.5 h5.5 M9.5 13 h5.5 M12 8 l-1 8 M15 8 l-1 8" fill="none" stroke="#fff" stroke-width="1.8" stroke-linecap="round"/></svg>`
	svgFileRust = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#b7410e"/><path d="M9 16 V8.5 h3.5 a2.3 2.3 0 0 1 0 4.6 H9 M12 13.1 L15.5 16" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFileC = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#5c6bc0"/><path d="M15.5 9.8 a4 4 0 1 0 0 4.4" fill="none" stroke="#fff" stroke-width="2.2" stroke-linecap="round"/></svg>`
	svgFileShell = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#3aa657"/><path d="M7.5 10 l3 2 -3 2 M12.5 15 h4" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFileSh = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#3aa657"/><path d="M7.5 10 l3 2 -3 2 M12.5 15 h4" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFileImg = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#9c27b0"/><circle cx="9.5" cy="10" r="1.4" fill="#fff"/><path d="M6.5 16 l4 -4 3 3 2 -2 2 3 z" fill="#fff"/></svg>`
	svgFileZip = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#c49000"/><path d="M7.5 9 h9 v7 h-9 z M7.5 11.2 h9 M10.5 9 v7" fill="none" stroke="#fff" stroke-width="1.7" stroke-linejoin="round"/></svg>`
	svgFilePdf = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#e53935"/><path d="M9 16 V8.5 h3.6 a2.4 2.4 0 0 1 0 4.8 H9" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFileTxt = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#607d8b"/><path d="M8 9 h8 M8 12 h8 M8 15 h5" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round"/></svg>`
	svgFileXml = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#e37933"/><path d="M10 9.5 l-2.5 2.5 2.5 2.5 M14 9.5 l2.5 2.5 -2.5 2.5" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFileCsv = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#2e9e5b"/><rect x="7.5" y="9" width="9" height="6.5" rx="1" fill="none" stroke="#fff" stroke-width="1.6"/><path d="M7.5 11.2 h9 M12 9 v6.5" fill="none" stroke="#fff" stroke-width="1.3"/></svg>`
	svgFileDb = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#455a64"/><ellipse cx="12" cy="9.5" rx="4" ry="1.6" fill="#fff"/><path d="M8 9.5 v5.5 a4 1.6 0 0 0 8 0 v-5.5" fill="none" stroke="#fff" stroke-width="1.6"/></svg>`
	svgFileFolder = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#4a90d9"/><path d="M5.5 8 h4 l1.6 2 h7.4 v7 h-13 z" fill="#fff"/></svg>`
	svgFileVue = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#42b883"/><path d="M6.5 8.5 L12 16 L17.5 8.5 M9.5 8.5 L12 12 L14.5 8.5" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFilePhp = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#777bb4"/><path d="M9 16 V8.5 h3.6 a2.4 2.4 0 0 1 0 4.8 H9 M7.5 9.2 c1.5 -1 3 -1 4.5 0" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFileRuby = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#cc342d"/><path d="M12 8 l4 3 -4 5 -4 -5 z" fill="#fff"/><path d="M8.5 11 h7" fill="none" stroke="#cc342d" stroke-width="1"/></svg>`
	svgFileSwift = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#f05138"/><path d="M6.5 13.2 c3.8 -5 8.8 -4.6 11 -2.2 -2 -0.2 -3 0.8 -3.4 2 0.5 1 -0.6 3 -3 3 -2.4 0 -3.8 -1.2 -4.6 -2.8 z" fill="#fff"/></svg>`
	svgFileKt = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#a97bff"/><path d="M9 8.5 v7 M15.5 8.5 L9 12 l6.5 3.5" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFileDoc = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#2b579a"/><path d="M7.5 9 l1.3 6 3.2 -4 3.2 4 1.3 -6" fill="none" stroke="#fff" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFileXls = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#1d6f42"/><path d="M8.5 9 l7 6 M15.5 9 l-7 6" fill="none" stroke="#fff" stroke-width="2.2" stroke-linecap="round"/></svg>`
	svgFilePpt = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#b7472a"/><path d="M9 16 V8.5 h3.6 a2.4 2.4 0 0 1 0 4.8 H9 M12.6 7.8 v1.4" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFileAudio = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#e91e63"/><circle cx="9" cy="15" r="2" fill="#fff"/><circle cx="15" cy="13.5" r="2" fill="#fff"/><path d="M11 15 V9 l6 -1.5 V13.5" fill="none" stroke="#fff" stroke-width="1.8" stroke-linejoin="round"/></svg>`
	svgFileVideo = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#8e24aa"/><path d="M9 8.5 l7 3.5 -7 3.5 z" fill="#fff"/></svg>`
	svgFileFont = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#455a64"/><path d="M7.5 16 l4.5 -7 4.5 7 M9.2 13 h5.6" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFileBinary = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#546e7a"/><rect x="8" y="8" width="8" height="8" rx="1.6" fill="none" stroke="#fff" stroke-width="1.8"/><path d="M10 11 h4 M10 13 h4" fill="none" stroke="#fff" stroke-width="1.6" stroke-linecap="round"/></svg>`
	svgFileYml = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#cb171e"/><path d="M7.5 9 l4.5 4 4.5 -4 M12 13 v3.5" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	svgFileGit = `<svg viewBox="0 0 24 24"><rect x="3" y="2.5" width="18" height="19" rx="3.5" fill="#f05033"/><circle cx="9" cy="8.5" r="1.6" fill="#fff"/><circle cx="9" cy="15.5" r="1.6" fill="#fff"/><circle cx="15.5" cy="11" r="1.6" fill="#fff"/><path d="M9 10.1 v4.8 M10.4 9.2 c2 0 3 0.8 3.5 1.4" fill="none" stroke="#fff" stroke-width="1.6" stroke-linecap="round"/></svg>`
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
