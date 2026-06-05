import React, { useEffect, useMemo, useState } from "react";
import { createRoot } from "react-dom/client";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { AlertCircle, CheckCircle2, Clock3, FileText, GitBranch, History, Play, RefreshCw, RotateCcw, Trash2, Upload, XCircle } from "lucide-react";
import "./styles.css";

type ReviewStatus = "queued" | "running" | "cloning" | "fetching_base" | "diffing" | "reviewing" | "done" | "failed" | "cancelled";

type Model = {
  providerId: string;
  modelId: string;
  label: string;
};

type UploadedFile = {
  name: string;
  content: string;
};

type Review = {
  id: string;
  repoUrl: string;
  branch: string;
  baseBranch: string;
  task: UploadedFile;
  styleFiles: UploadedFile[];
  model: Model;
  status: ReviewStatus;
  runnerLog?: string[];
  reportMd: string;
  error?: string;
  createdAt: string;
  updatedAt: string;
  completedAt?: string;
};

const statusLabel: Record<ReviewStatus, string> = {
  queued: "Ожидает запуска",
  running: "Выполняется",
  cloning: "Клонирование",
  fetching_base: "Загрузка base",
  diffing: "Подготовка diff",
  reviewing: "LLM-анализ",
  done: "Готово",
  failed: "Ошибка",
  cancelled: "Отменено"
};

const activeStatuses = new Set<ReviewStatus>(["queued", "running", "cloning", "fetching_base", "diffing", "reviewing"]);

const statusDescription: Record<ReviewStatus, string> = {
  queued: "Прогон лежит в Mongo-backed queue и ожидает свободного worker-а.",
  running: "Задача выполняется.",
  cloning: "Runner клонирует репозиторий и переключается на ветку.",
  fetching_base: "Runner загружает base branch для расчета diff всей ветки.",
  diffing: "Runner вычисляет merge-base и собирает diff.",
  reviewing: "Модель анализирует diff, задачу и стиль кода.",
  done: "Отчет готов.",
  failed: "Прогон завершился ошибкой.",
  cancelled: "Прогон отменен."
};

function normalizeReportMarkdown(report: string) {
  const trimmed = report.trim();
  const match = trimmed.match(/^```(?:markdown|md)?\s*\n([\s\S]*?)\n```$/i);
  return match ? match[1].trim() : report;
}

function App() {
  const [models, setModels] = useState<Model[]>([]);
  const [reviews, setReviews] = useState<Review[]>([]);
  const [selectedId, setSelectedId] = useState<string>("");
  const [repoUrl, setRepoUrl] = useState("");
  const [branch, setBranch] = useState("");
  const [baseBranch, setBaseBranch] = useState("main");
  const [modelKey, setModelKey] = useState("");
  const [taskFile, setTaskFile] = useState<File | null>(null);
  const [styleFiles, setStyleFiles] = useState<File[]>([]);
  const [taskText, setTaskText] = useState("");
  const [styleText, setStyleText] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [rerunningId, setRerunningId] = useState("");
  const [error, setError] = useState("");

  const selectedReview = useMemo(() => reviews.find((review) => review.id === selectedId) ?? reviews[0], [reviews, selectedId]);

  useEffect(() => {
    void loadModels();
    void loadReviews();
  }, []);

  useEffect(() => {
    if (models.length > 0 && modelKey === "") {
      setModelKey(`${models[0].providerId}/${models[0].modelId}`);
    }
  }, [models, modelKey]);

  useEffect(() => {
    const hasActiveReview = reviews.some((review) => activeStatuses.has(review.status));
    if (!hasActiveReview) {
      return;
    }
    const timer = window.setInterval(() => void loadReviews(), 3000);
    return () => window.clearInterval(timer);
  }, [reviews]);

  async function loadModels() {
    const response = await fetch("/api/models");
    const data = await response.json();
    setModels(Array.isArray(data) ? data : []);
  }

  async function loadReviews() {
    const response = await fetch("/api/reviews");
    const data = await response.json();
    const list: Review[] = Array.isArray(data) ? data : [];
    setReviews(list);
    if (list.length > 0 && selectedId === "") {
      setSelectedId(list[0].id);
    }
  }

  async function submitReview(event: React.FormEvent) {
    event.preventDefault();
    setError("");
    if (!taskFile && taskText.trim() === "") {
      setError("Загрузите markdown-файл задачи или заполните ручное описание.");
      return;
    }
    const [providerId, modelId] = modelKey.split("/");
    const form = new FormData();
    form.append("repoUrl", repoUrl);
    form.append("branch", branch);
    form.append("baseBranch", baseBranch);
    form.append("providerId", providerId);
    form.append("modelId", modelId);
    form.append("taskText", taskText);
    form.append("styleText", styleText);
    if (taskFile) {
      form.append("task", taskFile);
    }
    styleFiles.forEach((file) => form.append("styleFiles", file));

    setSubmitting(true);
    try {
      const response = await fetch("/api/reviews", { method: "POST", body: form });
      const body = await response.json();
      if (!response.ok) {
        throw new Error(body.error ?? "Не удалось создать ревью.");
      }
      setSelectedId(body.id);
      setTaskFile(null);
      setStyleFiles([]);
      setTaskText("");
      setStyleText("");
      await loadReviews();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Не удалось создать ревью.");
    } finally {
      setSubmitting(false);
    }
  }

  async function cancelReview(review: Review) {
    setError("");
    try {
      const response = await fetch(`/api/reviews/${review.id}/cancel`, { method: "POST" });
      const body = await response.json().catch(() => ({}));
      if (!response.ok) {
        throw new Error(body.error ?? "Не удалось отменить прогон.");
      }
      await loadReviews();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Не удалось отменить прогон.");
    }
  }

  async function rerunReview(review: Review) {
    setError("");
    setRerunningId(review.id);
    try {
      const response = await fetch(`/api/reviews/${review.id}/rerun`, { method: "POST" });
      const body = await response.json().catch(() => ({}));
      if (!response.ok) {
        throw new Error(body.error ?? "Не удалось повторить прогон.");
      }
      setSelectedId(body.id);
      await loadReviews();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Не удалось повторить прогон.");
    } finally {
      setRerunningId("");
    }
  }

  async function deleteReview(review: Review) {
    setError("");
    try {
      const response = await fetch(`/api/reviews/${review.id}`, { method: "DELETE" });
      if (!response.ok) {
        const body = await response.json().catch(() => ({}));
        throw new Error(body.error ?? "Не удалось удалить прогон.");
      }
      if (selectedId === review.id) {
        setSelectedId("");
      }
      await loadReviews();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Не удалось удалить прогон.");
    }
  }

  async function cleanupOldReviews() {
    setError("");
    try {
      const response = await fetch("/api/reviews/cleanup?days=30", { method: "POST" });
      const body = await response.json().catch(() => ({}));
      if (!response.ok) {
        throw new Error(body.error ?? "Не удалось очистить старые прогоны.");
      }
      await loadReviews();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Не удалось очистить старые прогоны.");
    }
  }

  function reuseReviewInput(review: Review) {
    setRepoUrl(review.repoUrl);
    setBranch(review.branch);
    setBaseBranch(review.baseBranch);
    setModelKey(`${review.model.providerId}/${review.model.modelId}`);
    setTaskFile(null);
    setStyleFiles([]);
    setTaskText(review.task?.content ?? "");
    setStyleText((review.styleFiles ?? []).map((file) => `# ${file.name}\n\n${file.content}`).join("\n\n"));
    setError("");
  }

  return (
    <main className="shell">
      <section className="sidebar">
        <div className="brand">
          <FileText size={26} />
          <div>
            <h1>LLM Review</h1>
            <span>Внутренний code review devtool</span>
          </div>
        </div>

        <form className="review-form" onSubmit={submitReview}>
          <label>
            Репозиторий
            <input value={repoUrl} onChange={(event) => setRepoUrl(event.target.value)} placeholder="git@git.company:team/repo.git" required />
          </label>
          <div className="branch-row">
            <label>
              Ветка
              <input value={branch} onChange={(event) => setBranch(event.target.value)} placeholder="feature/task" required />
            </label>
            <label>
              Base
              <input value={baseBranch} onChange={(event) => setBaseBranch(event.target.value)} required />
            </label>
          </div>
          <label>
            Модель
            <select value={modelKey} onChange={(event) => setModelKey(event.target.value)} required>
              {models.map((model) => (
                <option key={`${model.providerId}/${model.modelId}`} value={`${model.providerId}/${model.modelId}`}>
                  {model.providerId}/{model.modelId}
                </option>
              ))}
            </select>
          </label>
          <label className="file-field">
            <Upload size={18} />
            <span>{taskFile ? taskFile.name : "Задача из YouTrack (.md)"}</span>
            <input type="file" accept=".md,text/markdown" onChange={(event) => setTaskFile(event.target.files?.[0] ?? null)} />
          </label>
          <label>
            Описание задачи
            <textarea
              value={taskText}
              onChange={(event) => setTaskText(event.target.value)}
              placeholder="Можно вставить описание из YouTrack вручную"
              rows={5}
            />
          </label>
          <label className="file-field">
            <Upload size={18} />
            <span>{styleFiles.length > 0 ? `${styleFiles.length} style file(s)` : "Стиль кода (.md)"}</span>
            <input type="file" accept=".md,text/markdown" multiple onChange={(event) => setStyleFiles(Array.from(event.target.files ?? []))} />
          </label>
          <label>
            Стиль кода
            <textarea
              value={styleText}
              onChange={(event) => setStyleText(event.target.value)}
              placeholder="Можно описать правила стиля кода вручную"
              rows={4}
            />
          </label>
          {error && <p className="error-line">{error}</p>}
          <button className="primary-button" type="submit" disabled={submitting}>
            {submitting ? <RefreshCw size={18} className="spin" /> : <Play size={18} />}
            Запустить ревью
          </button>
        </form>

        <div className="history-title">
          <span>
            <History size={18} />
            История
          </span>
          <button className="icon-button" type="button" title="Удалить завершенные прогоны старше 30 дней" onClick={cleanupOldReviews}>
            <Trash2 size={16} />
          </button>
        </div>
        <div className="history-list">
          {reviews.map((review) => (
            <button key={review.id} className={`history-item ${selectedReview?.id === review.id ? "active" : ""}`} onClick={() => setSelectedId(review.id)}>
              <span className={`status-dot ${review.status}`} />
              <span className="history-main">{review.branch}</span>
              <span className="history-sub">{new Date(review.createdAt).toLocaleString()}</span>
            </button>
          ))}
        </div>
      </section>

      <section className="workspace">
        {selectedReview ? (
          <>
            <header className="review-header">
              <div>
                <div className="repo-line">
                  <GitBranch size={18} />
                  <span>{selectedReview.repoUrl}</span>
                </div>
                <h2>{selectedReview.branch}</h2>
              </div>
              <div className="header-actions">
                <button className="secondary-button" type="button" disabled={rerunningId === selectedReview.id} onClick={() => rerunReview(selectedReview)}>
                  {rerunningId === selectedReview.id ? <RefreshCw size={16} className="spin" /> : <RotateCcw size={16} />}
                  Повторить прогон
                </button>
                {activeStatuses.has(selectedReview.status) ? (
                  <button className="danger-button" type="button" onClick={() => cancelReview(selectedReview)}>
                    <XCircle size={16} />
                    Отменить
                  </button>
                ) : (
                  <button className="danger-button" type="button" onClick={() => deleteReview(selectedReview)}>
                    <Trash2 size={16} />
                    Удалить
                  </button>
                )}
                <StatusBadge status={selectedReview.status} />
              </div>
            </header>
            <div className="meta-strip">
              <span>Base: {selectedReview.baseBranch}</span>
              <span>Model: {selectedReview.model.providerId}/{selectedReview.model.modelId}</span>
              <span>Created: {new Date(selectedReview.createdAt).toLocaleString()}</span>
            </div>
            <section className="run-inputs">
              <div className="section-heading">
                <h3>Входные данные</h3>
                <button className="secondary-button" type="button" onClick={() => reuseReviewInput(selectedReview)}>
                  <RotateCcw size={16} />
                  Подставить в форму
                </button>
              </div>
              <div className="input-details-grid">
                <details className="input-details" open>
                  <summary>{selectedReview.task?.name || "Задача"}</summary>
                  <pre>{selectedReview.task?.content || "Описание задачи не сохранено."}</pre>
                </details>
                {(selectedReview.styleFiles ?? []).length > 0 ? (
                  selectedReview.styleFiles.map((file, index) => (
                    <details className="input-details" key={`${file.name}-${index}`}>
                      <summary>{file.name}</summary>
                      <pre>{file.content}</pre>
                    </details>
                  ))
                ) : (
                  <div className="muted-note">Стиль кода для этого прогона не задавался.</div>
                )}
              </div>
            </section>
            <section className="run-log">
              <div className="section-heading">
                <h3>Лог выполнения</h3>
              </div>
              {(selectedReview.runnerLog ?? []).length > 0 ? (
                <pre className="runner-log-output">{selectedReview.runnerLog?.join("\n\n")}</pre>
              ) : (
                <div className="muted-note">Лог выполнения пока пуст.</div>
              )}
            </section>
            <article className="report">
              {selectedReview.status === "failed" && <pre className="failure">{selectedReview.error}</pre>}
              {selectedReview.reportMd ? (
                <ReactMarkdown remarkPlugins={[remarkGfm]}>{normalizeReportMarkdown(selectedReview.reportMd)}</ReactMarkdown>
              ) : selectedReview.status === "failed" ? null : (
                <div className="empty-report">
                  <Clock3 size={32} />
                  <span>{statusDescription[selectedReview.status]}</span>
                </div>
              )}
            </article>
          </>
        ) : (
          <div className="empty-state">Создайте первое ревью или выберите запись из истории.</div>
        )}
      </section>
    </main>
  );
}

function StatusBadge({ status }: { status: ReviewStatus }) {
  const Icon = status === "done" ? CheckCircle2 : status === "failed" || status === "cancelled" ? AlertCircle : Clock3;
  return (
    <div className={`status-badge ${status}`}>
      <Icon size={18} />
      {statusLabel[status]}
    </div>
  );
}

createRoot(document.getElementById("root")!).render(<App />);
