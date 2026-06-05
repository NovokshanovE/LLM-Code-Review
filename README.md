# LLM Review Platform

Внутренний devtool для ревью веток через корпоративные OpenAI-compatible LLM-модели.

## Что уже есть

- Go backend с REST API.
- MongoDB для истории review jobs и markdown-отчетов.
- Mongo-backed worker queue для фоновой обработки прогонов.
- Docker runner: backend запускает контейнер, клонирует репозиторий, переключается на review-ветку и собирает diff всей ветки относительно merge-base с `baseBranch`.
- OpenAI-compatible агент: берет endpoint/model из локального конфига проекта и возвращает отчет в Markdown.
- React/Vite frontend: запуск ревью, загрузка YouTrack `.md`, загрузка style `.md`, история и красивый просмотр отчета.

Агент не запускает тесты и линтеры. В prompt явно передается ограничение проверять требования, стиль и diff.

## Запуск

Создайте локальный конфиг из шаблона:

```bash
cp .env.example .env
```

Создайте локальный конфиг моделей:

```bash
cp config/models.example.json config/models.local.json
```

Заполните в `.env` реальные локальные пути:

- `REVIEW_PLATFORM_ROOT` - абсолютный путь к этому репозиторию.
- `MODELS_CONFIG_HOST` - путь к локальному конфигу моделей проекта.
- `RUNNER_SSH_PATH` - путь к SSH-ключам, если репозитории клонируются по SSH.
- `RUNNER_USER` - UID:GID локального пользователя, например `1000:1000`, чтобы Docker runner не создавал root-owned artifacts.

Файлы `.env` и `config/models.local.json` игнорируются Git и не должны попадать в публичный репозиторий.

```bash
docker compose up --build
```

API будет доступен на `http://localhost:8080`.

Для фронтенда в dev-режиме:

```bash
npm install
npm run dev
```

UI будет доступен на `http://localhost:5173`.

## Конфигурация

Backend читает:

- `MONGO_URI`, по умолчанию `mongodb://localhost:27017`
- `MONGO_DATABASE`, по умолчанию `review_platform`
- `REVIEWS_ROOT`, по умолчанию `./data/reviews`
- `RUNNER_IMAGE`, по умолчанию `alpine/git:latest`
- `RUNNER_NETWORK`, по умолчанию `bridge`
- `RUNNER_CERTS_PATH`, опциональный путь к host trust store
- `RUNNER_SSH_PATH`, опциональный путь к SSH-конфигу/ключам
- `RUNNER_USER`, опциональный `UID:GID` для короткоживущих runner-контейнеров
- `RUNNER_GIT_SSL_VERIFY`, по умолчанию `true`
- `WORKER_CONCURRENCY`, количество параллельных worker-ов, по умолчанию `1`
- `MODELS_CONFIG`, путь к конфигу моделей внутри backend-контейнера

Реальные локальные пути, внутренние Git/LLM-адреса и параметры VPN/SSH задаются через `.env`.

Формат `config/models.local.json`:

```json
{
  "models": [
    {
      "providerId": "internal-review",
      "modelId": "review-model",
      "label": "Internal Review Model",
      "baseUrl": "https://llm.example.internal/v1",
      "apiKey": "replace-with-local-secret-or-empty",
      "timeoutMs": 600000
    }
  ]
}
```

## API

- `GET /api/models` - список моделей из конфига проекта.
- `GET /api/reviews` - история ревью.
- `GET /api/reviews/{id}` - отчет и статус.
- `POST /api/reviews/{id}/rerun` - повторный запуск с теми же repo/branch/base/model и входными данными.
- `POST /api/reviews/{id}/cancel` - отмена активного или ожидающего прогона.
- `DELETE /api/reviews/{id}` - удаление завершенного/отмененного прогона и его artifacts.
- `POST /api/reviews/cleanup?days=30` - удаление завершенных/ошибочных/отмененных прогонов старше указанного числа дней.
- `POST /api/reviews` - multipart form:
  - `repoUrl`
  - `branch`
  - `baseBranch`
  - `providerId`
  - `modelId`
  - `task` - один `.md`
  - `styleFiles` - несколько `.md`

## Статусы прогона

- `queued` - задача создана и ожидает, пока worker заберет ее из Mongo-backed queue.
- `cloning` - runner клонирует review-ветку.
- `fetching_base` - runner загружает base branch.
- `diffing` - runner вычисляет merge-base и diff всей ветки.
- `reviewing` - LLM анализирует diff и входные требования.
- `done` - отчет готов.
- `failed` - прогон завершился ошибкой.
- `cancelled` - прогон отменен пользователем.

Лог выполнения runner-а хранится отдельно от итогового Markdown-отчета и отображается в секции `Лог выполнения`.
Склонированный репозиторий, `diff.patch` и `tree.txt` используются только во время выполнения прогона и удаляются после подготовки данных для модели или при завершении с ошибкой/отменой. В истории остаются параметры запуска, входные данные, лог runner-а и итоговый отчет в MongoDB.

## UI

### Выбор репозитория, ветки и задачм
![alt text](images/image.png)
