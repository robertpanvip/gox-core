package scene

// 泛型 keyed For 快路径：编译期保留元素类型 T 与 key 类型 K，内部全程用 []T /
// map[typedKey[K]]，消除 ForGetterOfSignal 旧路径的「值 T→any 装箱」与「key→any 装箱」。
//
// 对外仍返回 *For（API 兼容，调用方 getter().(*scene.For) 不变）：For 的 Resolve /
// Dispose / Len / adopt* 在检测到 typed 非 nil 时委托到本引擎。旧 *For（any 擦除版）
// 原样保留，编译器在元素类型不可比较或 key 省略时继续走旧路径。
//
// 语义与 for.go 的信号化模式逐条对齐：each 在当前响应式上下文求值登记依赖、
// 同 key 值变化只写 item signal（不重建/不换 ID）、新项在新 Owner 下建子树、
// 删除项 Dispose Owner、重排只调顺序、short-circuit 命中零分配。

// typedKey 是重复 key 唯一化后的复合身份。K comparable 保证整个 struct comparable，
// 可直接作 map 键；seq 只在业务 key 重复时非零，与 for.go 的 dupKey 语义一致。
type typedKey[K comparable] struct {
	k   K
	seq int
}

type typedEntry[T comparable, K comparable] struct {
	key   typedKey[K]
	value T
	inst  *Instance
	owner Owner
	node  *Node
	item  Signal
}

// typedForRunner 是 *For 委托到泛型引擎的统一入口。无需导出：仅 For 内部调用。
type typedForRunner interface {
	resolve() *Instance
	dispose()
	length() int
	adoptSink(s *changeSink)
	adoptSinkDeep(s *changeSink)
	adoptBind(ctx *MountContext)
}

type typedForEngine[T comparable, K comparable] struct {
	shell  *For
	each   func() []T
	key    func(T) K
	render func(func() T) *Instance

	entries  map[typedKey[K]]*typedEntry[T, K]
	order    []typedKey[K]
	lastRoot *Instance

	keysBuf []typedKey[K]
	seenBuf map[K]int
}

func (e *typedForEngine[T, K]) resolve() *Instance {
	f := e.shell
	// 评审 P2-#8：与 untyped Resolve 一致，持锁只做 disposed 检查，each 在锁外
	// 求值（读到的 signal 仍登记为依赖）。避免 each panic 泄漏锁、或 each 内
	// 调用 Len/Dispose 时非重入互斥锁自锁死锁。
	f.mu.Lock()
	disposed := f.disposed
	f.mu.Unlock()
	if disposed {
		return nil
	}
	debugResolveCount.Add(1)
	items := e.each()

	// each 求值期间可能已被 Dispose，丢弃本次结果，不向已销毁的引擎写回。
	f.mu.Lock()
	disposed = f.disposed
	f.mu.Unlock()
	if disposed {
		return nil
	}

	// 稳态短路：长度相等且逐项值相等时直接复用上次 root，零分配。
	// 泛型版用 T 的 == 比较，不经过 any 接口——这是消除装箱的关键。
	if e.lastRoot != nil && len(items) == len(e.order) {
		unchanged := true
		for i, item := range items {
			entry, ok := e.entries[e.order[i]]
			if !ok || entry.value != item {
				unchanged = false
				break
			}
		}
		if unchanged {
			return e.lastRoot
		}
	}

	keys := e.keysForItems(items)

	type kv struct {
		key   typedKey[K]
		value T
	}
	newList := make([]kv, len(items))
	for i, item := range items {
		newList[i] = kv{key: keys[i], value: item}
	}

	keep := make(map[typedKey[K]]bool, len(newList))
	for _, e2 := range newList {
		keep[e2.key] = true
	}

	for k, entry := range e.entries {
		if !keep[k] {
			if entry.owner != nil {
				entry.owner.Dispose()
			}
			delete(e.entries, k)
		}
	}

	for _, x := range newList {
		if entry, ok := e.entries[x.key]; ok {
			if entry.value == x.value {
				continue // 同 key 同值：节点与子树原样复用
			}
			// 信号化根治：同 key 值变化只写 item signal，叶子 effect 精确重跑。
			entry.value = x.value
			if entry.item != nil {
				entry.item(x.value)
			}
			continue
		}
		itemID := nextNodeID()
		entry := &typedEntry[T, K]{
			key:   x.key,
			value: x.value,
			node:  &Node{Kind: "#frag", Type: NodeFragment, Props: map[string]any{}, ID: itemID, dirty: true},
		}
		e.entries[x.key] = entry
		e.buildEntry(entry)
	}

	if cap(e.order) < len(newList) {
		e.order = make([]typedKey[K], len(newList))
	} else {
		e.order = e.order[:len(newList)]
	}
	children := make([]*Node, 0, len(newList))
	for i, x := range newList {
		e.order[i] = x.key
		if entry := e.entries[x.key]; entry != nil {
			children = append(children, entry.node)
		}
	}

	root := &Node{Kind: "#root", Type: NodeFragment, Props: map[string]any{}, ID: nextNodeID(), dirty: true}
	for _, c := range children {
		c.parent = root
		root.Children = append(root.Children, c)
	}
	inst := &Instance{root: root}
	e.lastRoot = inst
	return inst
}

func (e *typedForEngine[T, K]) keysForItems(items []T) []typedKey[K] {
	if cap(e.keysBuf) < len(items) {
		e.keysBuf = make([]typedKey[K], len(items))
	}
	keys := e.keysBuf[:len(items)]
	if e.seenBuf == nil {
		e.seenBuf = make(map[K]int, len(items))
	}
	clear(e.seenBuf)
	var dupReported bool
	for i, item := range items {
		k := e.key(item) // K 值，不装箱
		if n, dup := e.seenBuf[k]; dup {
			e.seenBuf[k] = n + 1
			keys[i] = typedKey[K]{k: k, seq: n + 1}
			if !dupReported {
				dupReported = true
				if OnDuplicateKey != nil {
					OnDuplicateKey(k)
				}
			}
		} else {
			e.seenBuf[k] = 1
			keys[i] = typedKey[K]{k: k}
		}
	}
	return keys
}

func (e *typedForEngine[T, K]) buildEntry(entry *typedEntry[T, K]) {
	var oldRoot *Node
	if entry.inst != nil {
		oldRoot = entry.inst.root
	}
	entry.node.Children = nil
	if entry.item == nil {
		// item signal 仍是 any 存储（Reactive 接口），但只在「新增项」时装箱一次，
		// 不像旧路径每次 Resolve 都把全部元素装箱。
		entry.item = Reactive().NewSignal(entry.value)
	}
	f := e.shell
	entry.owner = Reactive().Root(func(o Owner) {
		build := func() {
			entry.inst = e.render(func() T {
				v := entry.item()
				t, ok := v.(T)
				if !ok {
					var zero T
					return zero
				}
				return t
			})
		}
		if f.scope != nil {
			Reactive().RunWithOwner(f.scope, build)
		} else {
			build()
		}
		if entry.inst == nil {
			return
		}
		if oldRoot != nil {
			rebaseTreeIDs(entry.inst.root, oldRoot)
		}
		entry.inst.mountInto(f.bctx, f.sink)
		for _, c := range entry.inst.root.Children {
			c.parent = entry.node
			entry.node.Children = append(entry.node.Children, c)
		}
	})
}

func (e *typedForEngine[T, K]) adoptSink(s *changeSink) {
	// sink 由 *For.adoptSink 写入 shell.sink，引擎 resolve 时直接读取，无需额外动作。
}

func (e *typedForEngine[T, K]) adoptSinkDeep(s *changeSink) {
	for _, entry := range e.entries {
		adoptSinkDeep(entry.inst, s)
	}
}

func (e *typedForEngine[T, K]) adoptBind(ctx *MountContext) {
	for _, entry := range e.entries {
		if entry.inst == nil {
			continue
		}
		if e.shell.sink != nil {
			adoptSinkDeep(entry.inst, e.shell.sink)
		}
		entry.inst.rebindWith(ctx)
	}
}

func (e *typedForEngine[T, K]) dispose() {
	entries := e.entries
	e.entries = nil
	e.order = nil
	var caught []any
	for _, entry := range entries {
		if entry.owner != nil {
			caught = append(caught, runFuncSafely(entry.owner.Dispose)...)
		}
	}
	repanicDisposeErrors(caught)
}

func (e *typedForEngine[T, K]) length() int { return len(e.entries) }

// ForGetterOfSignalTyped 是零装箱快路径工厂：T 与 K 均在编译期保留，内部不把元素
// 或 key 擦除成 any。key 省略（nil）时无法构造具体 K，回退到旧的 ForGetterOfSignal
// 下标 key 路径——语义不变，只是该场景仍有一次 int key 装箱。
func ForGetterOfSignalTyped[T comparable, K comparable](
	each func() []T,
	key func(T) K,
	render func(func() T) *Instance,
) func() any {
	if key == nil {
		return ForGetterOfSignal(each, nil, render)
	}
	f := &For{scope: Reactive().CurrentOwner()}
	eng := &typedForEngine[T, K]{
		shell:   f,
		each:    each,
		key:     key,
		render:  render,
		entries: make(map[typedKey[K]]*typedEntry[T, K]),
	}
	f.typed = eng
	return func() any { return f }
}
