package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type Template struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	Tasks     []Task    `json:"tasks,omitempty"`
}

type Task struct {
	ID         int64  `json:"id"`
	TemplateID int64  `json:"template_id"`
	Title      string `json:"title"`
	SortOrder  int    `json:"sort_order"`
}

type Checklist struct {
	ID           int64           `json:"id"`
	TemplateID   int64           `json:"template_id"`
	TemplateName string          `json:"template_name"`
	EmployeeName string          `json:"employee_name"`
	Token        string          `json:"token"`
	CreatedAt    time.Time       `json:"created_at"`
	Items        []ChecklistItem `json:"items,omitempty"`
	Progress     float64         `json:"progress"`
}

type ChecklistItem struct {
	ID          int64      `json:"id"`
	ChecklistID int64      `json:"checklist_id"`
	TaskID      int64      `json:"task_id"`
	TaskTitle   string     `json:"task_title"`
	Completed   bool       `json:"completed"`
	CompletedAt *time.Time `json:"completed_at"`
	SortOrder   int        `json:"sort_order"`
}

var db *sql.DB

func initDB() {
	var err error
	db, err = sql.Open("sqlite3", "./onboarding.db")
	if err != nil {
		log.Fatal(err)
	}

	schema := `
	CREATE TABLE IF NOT EXISTS templates (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS tasks (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		template_id INTEGER NOT NULL,
		title TEXT NOT NULL,
		sort_order INTEGER NOT NULL DEFAULT 0,
		FOREIGN KEY (template_id) REFERENCES templates(id) ON DELETE CASCADE
	);

	CREATE TABLE IF NOT EXISTS checklists (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		template_id INTEGER NOT NULL,
		employee_name TEXT NOT NULL,
		token TEXT NOT NULL UNIQUE,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (template_id) REFERENCES templates(id)
	);

	CREATE TABLE IF NOT EXISTS checklist_items (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		checklist_id INTEGER NOT NULL,
		task_id INTEGER NOT NULL,
		task_title TEXT NOT NULL,
		completed BOOLEAN NOT NULL DEFAULT 0,
		completed_at DATETIME,
		sort_order INTEGER NOT NULL DEFAULT 0,
		FOREIGN KEY (checklist_id) REFERENCES checklists(id) ON DELETE CASCADE
	);

	CREATE INDEX IF NOT EXISTS idx_checklists_token ON checklists(token);
	`
	_, err = db.Exec(schema)
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	initDB()
	defer db.Close()

	http.HandleFunc("/", indexHandler)
	http.HandleFunc("/admin", adminHandler)
	http.HandleFunc("/employee", employeeHandler)

	http.HandleFunc("/api/templates", templatesHandler)
	http.HandleFunc("/api/templates/", templateHandler)
	http.HandleFunc("/api/checklists", checklistsHandler)
	http.HandleFunc("/api/checklists/", checklistHandler)

	fmt.Println("Server starting on http://localhost:8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}

func indexHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

func adminHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(adminHTML))
}

func employeeHandler(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if token == "" {
		http.Error(w, "缺少token参数", http.StatusBadRequest)
		return
	}
	tmpl := template.Must(template.New("employee").Parse(employeeHTML))
	tmpl.Execute(w, token)
}

func templatesHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		listTemplates(w, r)
	case "POST":
		createTemplate(w, r)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func listTemplates(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query(`SELECT id, name, created_at FROM templates ORDER BY created_at DESC`)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	templates := []Template{}
	for rows.Next() {
		var t Template
		err := rows.Scan(&t.ID, &t.Name, &t.CreatedAt)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		taskRows, err := db.Query(`SELECT id, title, sort_order FROM tasks WHERE template_id = ? ORDER BY sort_order`, t.ID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		for taskRows.Next() {
			var task Task
			err := taskRows.Scan(&task.ID, &task.Title, &task.SortOrder)
			if err != nil {
				taskRows.Close()
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			t.Tasks = append(t.Tasks, task)
		}
		taskRows.Close()

		templates = append(templates, t)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(templates)
}

func createTemplate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name  string   `json:"name"`
		Tasks []string `json:"tasks"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Name == "" || len(req.Tasks) == 0 {
		http.Error(w, "模板名称和任务不能为空", http.StatusBadRequest)
		return
	}

	tx, err := db.Begin()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	res, err := tx.Exec(`INSERT INTO templates (name) VALUES (?)`, req.Name)
	if err != nil {
		tx.Rollback()
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	templateID, _ := res.LastInsertId()

	for i, title := range req.Tasks {
		title = strings.TrimSpace(title)
		if title == "" {
			continue
		}
		_, err := tx.Exec(`INSERT INTO tasks (template_id, title, sort_order) VALUES (?, ?, ?)`, templateID, title, i)
		if err != nil {
			tx.Rollback()
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	if err := tx.Commit(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]int64{"id": templateID})
}

func templateHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "DELETE" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	idStr := strings.TrimPrefix(r.URL.Path, "/api/templates/")
	if idStr == "" {
		http.Error(w, "Missing template ID", http.StatusBadRequest)
		return
	}

	_, err := db.Exec(`DELETE FROM templates WHERE id = ?`, idStr)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func checklistsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		listChecklists(w, r)
	case "POST":
		createChecklist(w, r)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func listChecklists(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query(`
		SELECT c.id, c.template_id, c.employee_name, c.token, c.created_at, t.name
		FROM checklists c
		JOIN templates t ON c.template_id = t.id
		ORDER BY c.created_at DESC
	`)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	checklists := []Checklist{}
	for rows.Next() {
		var cl Checklist
		err := rows.Scan(&cl.ID, &cl.TemplateID, &cl.EmployeeName, &cl.Token, &cl.CreatedAt, &cl.TemplateName)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		var total, completed int
		db.QueryRow(`SELECT COUNT(*), SUM(CASE WHEN completed THEN 1 ELSE 0 END) FROM checklist_items WHERE checklist_id = ?`, cl.ID).Scan(&total, &completed)
		if total > 0 {
			cl.Progress = float64(completed) / float64(total) * 100
		}

		checklists = append(checklists, cl)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(checklists)
}

func createChecklist(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TemplateID   int64  `json:"template_id"`
		EmployeeName string `json:"employee_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.TemplateID == 0 || req.EmployeeName == "" {
		http.Error(w, "模板ID和员工姓名不能为空", http.StatusBadRequest)
		return
	}

	taskRows, err := db.Query(`SELECT id, title, sort_order FROM tasks WHERE template_id = ? ORDER BY sort_order`, req.TemplateID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var tasks []Task
	for taskRows.Next() {
		var task Task
		if err := taskRows.Scan(&task.ID, &task.Title, &task.SortOrder); err != nil {
			taskRows.Close()
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		tasks = append(tasks, task)
	}
	taskRows.Close()

	if len(tasks) == 0 {
		http.Error(w, "模板没有任务项", http.StatusBadRequest)
		return
	}

	tx, err := db.Begin()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	token := fmt.Sprintf("%d_%s", time.Now().Unix(), randomString(8))
	res, err := tx.Exec(`INSERT INTO checklists (template_id, employee_name, token) VALUES (?, ?, ?)`, req.TemplateID, req.EmployeeName, token)
	if err != nil {
		tx.Rollback()
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	checklistID, _ := res.LastInsertId()

	for _, task := range tasks {
		_, err := tx.Exec(`INSERT INTO checklist_items (checklist_id, task_id, task_title, sort_order) VALUES (?, ?, ?, ?)`,
			checklistID, task.ID, task.Title, task.SortOrder)
		if err != nil {
			tx.Rollback()
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	if err := tx.Commit(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"id":    checklistID,
		"token": token,
	})
}

func checklistHandler(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/checklists/")

	if strings.Contains(path, "/items/") {
		parts := strings.Split(path, "/items/")
		if len(parts) == 2 && r.Method == "PUT" {
			toggleItem(w, r, parts[0], parts[1])
			return
		}
	}

	if r.Method == "GET" {
		getChecklistByToken(w, r, path)
		return
	}

	if r.Method == "DELETE" {
		_, err := db.Exec(`DELETE FROM checklists WHERE id = ?`, path)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

func getChecklistIDByToken(token string) (int64, error) {
	var id int64
	err := db.QueryRow(`SELECT id FROM checklists WHERE token = ?`, token).Scan(&id)
	return id, err
}

func getChecklistByToken(w http.ResponseWriter, r *http.Request, token string) {
	var cl Checklist
	err := db.QueryRow(`
		SELECT c.id, c.template_id, c.employee_name, c.token, c.created_at, t.name
		FROM checklists c
		JOIN templates t ON c.template_id = t.id
		WHERE c.token = ?
	`, token).Scan(&cl.ID, &cl.TemplateID, &cl.EmployeeName, &cl.Token, &cl.CreatedAt, &cl.TemplateName)
	if err != nil {
		http.Error(w, "清单不存在", http.StatusNotFound)
		return
	}

	rows, err := db.Query(`
		SELECT id, task_id, task_title, completed, completed_at, sort_order
		FROM checklist_items WHERE checklist_id = ? ORDER BY sort_order
	`, cl.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	for rows.Next() {
		var item ChecklistItem
		err := rows.Scan(&item.ID, &item.TaskID, &item.TaskTitle, &item.Completed, &item.CompletedAt, &item.SortOrder)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		cl.Items = append(cl.Items, item)
	}

	total := len(cl.Items)
	completed := 0
	for _, item := range cl.Items {
		if item.Completed {
			completed++
		}
	}
	if total > 0 {
		cl.Progress = float64(completed) / float64(total) * 100
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(cl)
}

func toggleItem(w http.ResponseWriter, r *http.Request, token, itemID string) {
	checklistID, err := getChecklistIDByToken(token)
	if err != nil {
		http.Error(w, "无效的token", http.StatusUnauthorized)
		return
	}

	var count int
	err = db.QueryRow(`SELECT COUNT(*) FROM checklist_items WHERE id = ? AND checklist_id = ?`, itemID, checklistID).Scan(&count)
	if err != nil || count == 0 {
		http.Error(w, "任务项不存在或无权操作", http.StatusForbidden)
		return
	}

	var req struct {
		Completed bool `json:"completed"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if req.Completed {
		_, err = db.Exec(`UPDATE checklist_items SET completed = 1, completed_at = CURRENT_TIMESTAMP WHERE id = ? AND checklist_id = ?`, itemID, checklistID)
	} else {
		_, err = db.Exec(`UPDATE checklist_items SET completed = 0, completed_at = NULL WHERE id = ? AND checklist_id = ?`, itemID, checklistID)
	}

	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func randomString(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[time.Now().UnixNano()%int64(len(letters))]
		time.Sleep(1 * time.Nanosecond)
	}
	return string(b)
}

const adminHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>入职清单 - 管理员</title>
<style>
* { box-sizing: border-box; margin: 0; padding: 0; }
body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; background: #f5f7fa; color: #333; padding: 20px; }
.container { max-width: 1200px; margin: 0 auto; }
h1 { margin-bottom: 20px; color: #2c3e50; }
.tabs { display: flex; gap: 10px; margin-bottom: 20px; }
.tab { padding: 10px 20px; background: #e0e6ed; border: none; border-radius: 6px; cursor: pointer; font-size: 14px; }
.tab.active { background: #3498db; color: white; }
.panel { display: none; background: white; padding: 20px; border-radius: 8px; box-shadow: 0 2px 8px rgba(0,0,0,0.08); }
.panel.active { display: block; }
.form-group { margin-bottom: 15px; }
label { display: block; margin-bottom: 5px; font-weight: 500; }
input[type="text"] { width: 100%; padding: 10px; border: 1px solid #ddd; border-radius: 6px; font-size: 14px; }
.task-input { display: flex; gap: 10px; margin-bottom: 10px; }
.task-input input { flex: 1; }
.btn { padding: 10px 20px; border: none; border-radius: 6px; cursor: pointer; font-size: 14px; font-weight: 500; }
.btn-primary { background: #3498db; color: white; }
.btn-primary:hover { background: #2980b9; }
.btn-danger { background: #e74c3c; color: white; }
.btn-success { background: #2ecc71; color: white; }
.btn-sm { padding: 5px 12px; font-size: 12px; }
.template-card, .checklist-card { border: 1px solid #eee; padding: 15px; border-radius: 6px; margin-bottom: 10px; }
.template-card h3, .checklist-card h3 { margin-bottom: 8px; }
.task-list { list-style: none; margin: 10px 0; padding-left: 20px; }
.task-list li { margin: 5px 0; color: #666; }
.progress-bar { width: 100%; height: 8px; background: #eee; border-radius: 4px; overflow: hidden; margin: 8px 0; }
.progress-fill { height: 100%; background: #2ecc71; transition: width 0.3s; }
.progress-text { font-size: 12px; color: #666; }
.empty { text-align: center; color: #999; padding: 40px; }
.link { color: #3498db; text-decoration: none; word-break: break-all; font-size: 12px; }
select { width: 100%; padding: 10px; border: 1px solid #ddd; border-radius: 6px; font-size: 14px; }
.grid { display: grid; grid-template-columns: 1fr 1fr; gap: 20px; }
.remove-btn { background: #e74c3c; color: white; border: none; padding: 10px; border-radius: 6px; cursor: pointer; }
</style>
</head>
<body>
<div class="container">
  <h1>📋 入职清单管理系统</h1>
  <div class="tabs">
    <button class="tab active" data-tab="templates">模板管理</button>
    <button class="tab" data-tab="checklists">员工清单</button>
  </div>

  <div id="templates" class="panel active">
    <div style="margin-bottom: 20px;">
      <h2 style="margin-bottom: 15px;">创建新模板</h2>
      <div class="form-group">
        <label>模板名称</label>
        <input type="text" id="templateName" placeholder="如：技术部新员工入职清单">
      </div>
      <div id="taskInputs">
        <div class="task-input">
          <input type="text" class="task-input-item" placeholder="任务项 1">
          <button class="remove-btn" onclick="removeTask(this)">×</button>
        </div>
      </div>
      <button class="btn" style="margin: 10px 0;" onclick="addTask()">+ 添加任务项</button>
      <br>
      <button class="btn btn-primary" onclick="createTemplate()">创建模板</button>
    </div>
    <hr style="margin: 20px 0;">
    <h2 style="margin-bottom: 15px;">已有模板</h2>
    <div id="templateList"></div>
  </div>

  <div id="checklists" class="panel">
    <div style="margin-bottom: 20px;">
      <h2 style="margin-bottom: 15px;">为新员工创建清单</h2>
      <div class="grid">
        <div class="form-group">
          <label>选择模板</label>
          <select id="selectTemplate"></select>
        </div>
        <div class="form-group">
          <label>员工姓名</label>
          <input type="text" id="employeeName" placeholder="请输入新员工姓名">
        </div>
      </div>
      <button class="btn btn-success" onclick="createChecklist()">创建入职清单</button>
    </div>
    <hr style="margin: 20px 0;">
    <h2 style="margin-bottom: 15px;">员工入职进度</h2>
    <div id="checklistList"></div>
  </div>
</div>

<script>
let templates = [];

async function loadTemplates() {
  const res = await fetch('/api/templates');
  templates = await res.json();
  renderTemplates();
  renderTemplateSelect();
}

async function loadChecklists() {
  const res = await fetch('/api/checklists');
  const checklists = await res.json();
  renderChecklists(checklists);
}

function renderTemplates() {
  const container = document.getElementById('templateList');
  if (templates.length === 0) {
    container.innerHTML = '<div class="empty">暂无模板，请先创建</div>';
    return;
  }
  var html = '';
  for (var i = 0; i < templates.length; i++) {
    var t = templates[i];
    var tasksHtml = '';
    for (var j = 0; j < t.tasks.length; j++) {
      tasksHtml += '<li>• ' + escapeHtml(t.tasks[j].title) + '</li>';
    }
    html += '<div class="template-card">' +
      '<div style="display: flex; justify-content: space-between; align-items: start;">' +
        '<div>' +
          '<h3>' + escapeHtml(t.name) + '</h3>' +
          '<div style="font-size: 12px; color: #999; margin-bottom: 8px;">创建于 ' + new Date(t.created_at).toLocaleString('zh-CN') + '</div>' +
          '<ul class="task-list">' + tasksHtml + '</ul>' +
        '</div>' +
        '<button class="btn btn-danger btn-sm" onclick="deleteTemplate(' + t.id + ')">删除</button>' +
      '</div>' +
    '</div>';
  }
  container.innerHTML = html;
}

function renderTemplateSelect() {
  const select = document.getElementById('selectTemplate');
  if (templates.length === 0) {
    select.innerHTML = '<option value="">请先创建模板</option>';
    return;
  }
  var html = '';
  for (var i = 0; i < templates.length; i++) {
    var t = templates[i];
    html += '<option value="' + t.id + '">' + escapeHtml(t.name) + ' (' + t.tasks.length + '个任务)</option>';
  }
  select.innerHTML = html;
}

function renderChecklists(checklists) {
  const container = document.getElementById('checklistList');
  if (checklists.length === 0) {
    container.innerHTML = '<div class="empty">暂无员工清单</div>';
    return;
  }
  var html = '';
  for (var i = 0; i < checklists.length; i++) {
    var c = checklists[i];
    html += '<div class="checklist-card">' +
      '<div style="display: flex; justify-content: space-between; align-items: start;">' +
        '<div style="flex: 1; margin-right: 15px;">' +
          '<h3>' + escapeHtml(c.employee_name) + ' - ' + escapeHtml(c.template_name) + '</h3>' +
          '<div style="font-size: 12px; color: #999; margin-bottom: 8px;">创建于 ' + new Date(c.created_at).toLocaleString('zh-CN') + '</div>' +
          '<div class="progress-bar"><div class="progress-fill" style="width: ' + c.progress + '%"></div></div>' +
          '<div class="progress-text">完成进度: ' + c.progress.toFixed(1) + '%</div>' +
          '<div style="margin-top: 10px;">' +
            '<a href="/employee?token=' + c.token + '" class="link" target="_blank">🔗 员工链接: /employee?token=' + c.token + '</a>' +
          '</div>' +
        '</div>' +
        '<button class="btn btn-danger btn-sm" onclick="deleteChecklist(' + c.id + ')">删除</button>' +
      '</div>' +
    '</div>';
  }
  container.innerHTML = html;
}

function addTask() {
  const container = document.getElementById('taskInputs');
  const count = container.children.length + 1;
  const div = document.createElement('div');
  div.className = 'task-input';
  div.innerHTML = '<input type="text" class="task-input-item" placeholder="任务项 ' + count + '">' +
    '<button class="remove-btn" onclick="removeTask(this)">×</button>';
  container.appendChild(div);
}

function removeTask(btn) {
  const container = document.getElementById('taskInputs');
  if (container.children.length > 1) {
    btn.parentElement.remove();
  }
}

async function createTemplate() {
  const name = document.getElementById('templateName').value.trim();
  const taskInputs = document.querySelectorAll('.task-input-item');
  const tasks = [];
  for (var i = 0; i < taskInputs.length; i++) {
    var v = taskInputs[i].value.trim();
    if (v) tasks.push(v);
  }

  if (!name) { alert('请输入模板名称'); return; }
  if (tasks.length === 0) { alert('请至少添加一个任务项'); return; }

  const res = await fetch('/api/templates', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name: name, tasks: tasks })
  });

  if (res.ok) {
    document.getElementById('templateName').value = '';
    document.getElementById('taskInputs').innerHTML = '<div class="task-input"><input type="text" class="task-input-item" placeholder="任务项 1"><button class="remove-btn" onclick="removeTask(this)">×</button></div>';
    loadTemplates();
    alert('模板创建成功！');
  } else {
    alert('创建失败: ' + await res.text());
  }
}

async function deleteTemplate(id) {
  if (!confirm('确定删除此模板吗？')) return;
  await fetch('/api/templates/' + id, { method: 'DELETE' });
  loadTemplates();
}

async function createChecklist() {
  const templateId = document.getElementById('selectTemplate').value;
  const employeeName = document.getElementById('employeeName').value.trim();

  if (!templateId) { alert('请选择模板'); return; }
  if (!employeeName) { alert('请输入员工姓名'); return; }

  const res = await fetch('/api/checklists', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ template_id: parseInt(templateId), employee_name: employeeName })
  });

  if (res.ok) {
    const data = await res.json();
    document.getElementById('employeeName').value = '';
    loadChecklists();
    alert('清单创建成功！员工链接已生成。');
  } else {
    alert('创建失败: ' + await res.text());
  }
}

async function deleteChecklist(id) {
  if (!confirm('确定删除此清单吗？')) return;
  await fetch('/api/checklists/' + id, { method: 'DELETE' });
  loadChecklists();
}

function escapeHtml(s) {
  return String(s).replace(/[&<>"']/g, function(c) {
    return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
  });
}

document.querySelectorAll('.tab').forEach(function(tab) {
  tab.addEventListener('click', function() {
    document.querySelectorAll('.tab').forEach(function(t) { t.classList.remove('active'); });
    document.querySelectorAll('.panel').forEach(function(p) { p.classList.remove('active'); });
    tab.classList.add('active');
    document.getElementById(tab.dataset.tab).classList.add('active');
    if (tab.dataset.tab === 'checklists') loadChecklists();
  });
});

loadTemplates();
</script>
</body>
</html>`

const employeeHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>入职清单</title>
<style>
* { box-sizing: border-box; margin: 0; padding: 0; }
body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; background: #f5f7fa; color: #333; padding: 20px; }
.container { max-width: 800px; margin: 0 auto; }
.card { background: white; padding: 25px; border-radius: 12px; box-shadow: 0 4px 12px rgba(0,0,0,0.08); }
h1 { margin-bottom: 5px; color: #2c3e50; font-size: 24px; }
.subtitle { color: #7f8c8d; margin-bottom: 20px; font-size: 14px; }
.progress-container { margin-bottom: 25px; }
.progress-label { display: flex; justify-content: space-between; margin-bottom: 8px; font-size: 14px; font-weight: 500; }
.progress-bar { width: 100%; height: 12px; background: #ecf0f1; border-radius: 6px; overflow: hidden; }
.progress-fill { height: 100%; background: linear-gradient(90deg, #2ecc71, #27ae60); transition: width 0.5s ease; }
.item { display: flex; align-items: flex-start; gap: 12px; padding: 15px; border: 1px solid #e8e8e8; border-radius: 8px; margin-bottom: 10px; transition: all 0.2s; cursor: pointer; }
.item:hover { border-color: #3498db; background: #f8fbfe; }
.item.completed { background: #f0fff4; border-color: #a8e6cf; }
.item input[type="checkbox"] { width: 20px; height: 20px; margin-top: 2px; cursor: pointer; accent-color: #2ecc71; }
.item-content { flex: 1; }
.item-title { font-size: 15px; line-height: 1.5; }
.item.completed .item-title { text-decoration: line-through; color: #95a5a6; }
.item-time { font-size: 12px; color: #95a5a6; margin-top: 5px; }
.completed-badge { margin-left: auto; background: #2ecc71; color: white; padding: 3px 10px; border-radius: 12px; font-size: 12px; }
.empty { text-align: center; color: #999; padding: 40px; }
.loading { text-align: center; padding: 40px; color: #999; }
.celebration { text-align: center; padding: 30px; background: linear-gradient(135deg, #e8f5e9, #c8e6c9); border-radius: 12px; margin-bottom: 20px; }
.celebration h2 { color: #2e7d32; margin-bottom: 10px; }
.celebration p { color: #388e3c; }
</style>
</head>
<body>
<div class="container">
  <div class="card">
    <div id="content"></div>
  </div>
</div>

<script>
const token = "{{.}}";
let checklist = null;

async function loadChecklist() {
  const res = await fetch('/api/checklists/' + token);
  if (!res.ok) {
    document.getElementById('content').innerHTML = '<div class="empty">链接无效，请检查链接是否正确。</div>';
    return;
  }
  checklist = await res.json();
  render();
}

function render() {
  const allCompleted = checklist.items.length > 0 && checklist.items.every(function(i) { return i.completed; });
  const completedCount = checklist.items.filter(function(i) { return i.completed; }).length;

  let html = '<h1>👋 你好，' + escapeHtml(checklist.employee_name) + '</h1>' +
    '<p class="subtitle">' + escapeHtml(checklist.template_name) + ' · 共 ' + checklist.items.length + ' 项任务</p>';

  if (allCompleted) {
    html += '<div class="celebration"><h2>🎉 恭喜！所有任务已完成！</h2><p>你已成功完成所有入职事项，欢迎加入团队！</p></div>';
  }

  html += '<div class="progress-container">' +
    '<div class="progress-label"><span>完成进度</span><span>' + completedCount + ' / ' + checklist.items.length + ' (' + checklist.progress.toFixed(1) + '%)</span></div>' +
    '<div class="progress-bar"><div class="progress-fill" style="width: ' + checklist.progress + '%"></div></div>' +
  '</div>';

  html += '<div class="items">';
  for (var idx = 0; idx < checklist.items.length; idx++) {
    var item = checklist.items[idx];
    var timeHtml = '';
    if (item.completed && item.completed_at) {
      timeHtml = '<div class="item-time">✓ 完成于 ' + new Date(item.completed_at).toLocaleString('zh-CN') + '</div>';
    }
    var badgeHtml = item.completed ? '<span class="completed-badge">已完成</span>' : '';
    html += '<div class="item ' + (item.completed ? 'completed' : '') + '" onclick="toggleItem(' + item.id + ', ' + idx + ')">' +
      '<input type="checkbox" ' + (item.completed ? 'checked' : '') + ' onclick="event.stopPropagation(); toggleItem(' + item.id + ', ' + idx + ')">' +
      '<div class="item-content"><div class="item-title">' + (idx + 1) + '. ' + escapeHtml(item.task_title) + '</div>' + timeHtml + '</div>' +
      badgeHtml +
    '</div>';
  }
  html += '</div>';

  document.getElementById('content').innerHTML = html;
}

async function toggleItem(itemId, index) {
  const item = checklist.items[index];
  const newCompleted = !item.completed;

  const res = await fetch('/api/checklists/' + token + '/items/' + itemId, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ completed: newCompleted })
  });

  if (res.ok) {
    item.completed = newCompleted;
    item.completed_at = newCompleted ? new Date().toISOString() : null;

    const total = checklist.items.length;
    const completed = checklist.items.filter(function(i) { return i.completed; }).length;
    checklist.progress = total > 0 ? (completed / total * 100) : 0;

    render();
  }
}

function escapeHtml(s) {
  return String(s).replace(/[&<>"']/g, function(c) {
    return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
  });
}

loadChecklist();
</script>
</body>
</html>`
