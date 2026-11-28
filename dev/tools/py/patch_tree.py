import io, os, re
D = r"C:\Users\XOS\Desktop\自定义\塔科夫地图"
P = os.path.join(D, "index.html")
s = open(P, encoding="utf-8").read()

def sub(old, new, count=1):
    global s
    assert old in s, "anchor missing: " + old[:70]
    s = s.replace(old, new, count)

# 1. globals
sub("let allTasks = [], selectedTasks = new Set(), tasksReady = false, taskSig = '', saveTimer;",
    "let allTasks = [], selectedTasks = new Set(), doneTasks = new Set(), expandedTasks = new Set(),\n    taskIndex = new Map(), prereqNames = new Map(), tasksReady = false, taskSig = '', saveTimer;")

# 2. persist done too
sub("body: JSON.stringify({ids: [...selectedTasks]})}).catch(() => {});",
    "body: JSON.stringify({ids: [...selectedTasks], done: [...doneTasks]})}).catch(() => {});")

# 3. load done
sub("  selectedTasks = new Set((d && d.ids) || []);",
    "  selectedTasks = new Set((d && d.ids) || []);\n  doneTasks = new Set((d && d.done) || []);")

# 4. task meta wording
sub("  document.querySelector('#taskmeta').textContent = chosen ? chosen + ' / ' + items.length + ' 已勾选' : items.length + ' 个任务';",
    "  const finished = items.filter(task => doneTasks.has(task.id)).length;\n  document.querySelector('#taskmeta').textContent = (finished ? '已完成 ' + finished + ' · ' : '') + (chosen ? chosen + ' / ' + items.length + ' 进行中' : items.length + ' 个任务');")

# 5. replace renderTaskList body
start = s.index("function renderTaskList() {")
end = s.index("\nfunction renderQuestMarks() {")
new_fn = open(os.path.join(r"C:\Users\XOS\Documents\deepseek-harness\default-workspace", "tree_ui.js"), encoding="utf-8").read()
s = s[:start] + new_fn + s[end:]

open(P, "w", encoding="utf-8", newline="\n").write(s)
print("patched", len(s))
