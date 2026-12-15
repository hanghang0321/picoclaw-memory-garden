<p align="center">
  <img src="assets/memory-garden.svg" width="100%" alt="PicoClaw Memory Garden">
</p>

<p align="center">
  <a href="README.md">简体中文</a>　·　<a href="README.en.md">English</a>　·　<a href="README.ja.md">日本語</a>　·　<strong>한국어</strong>
</p>

<h1 align="center">PicoClaw Memory Garden</h1>

<p align="center">
  <strong>창가의 방울토마토, 오늘부터 이름은 방울이예요. 내일도 그렇게 불러 주세요. 🍅</strong><br>
  <a href="#try">내 컴퓨터에서 체험하기</a> · <a href="#grow">대화에 적용하기</a> · <a href="#privacy">개인정보와 삭제</a> · <a href="#tests">성능과 한계</a>
</p>

[Sipeed의 PicoClaw](https://github.com/sipeed/picoclaw)에 직접 읽고 고치고 지울 수 있는 로컬 기억 기능을 더한 **비공식 오픈 소스 포크**입니다. 새 대화창을 열어도 어제 나눈 이야기를 이어갈 수 있어요.

| 🌱 첫째 날 | 🌼 둘째 날 | 📖 기록을 펼쳐 보면 |
| --- | --- | --- |
| “창가에 둔 방울토마토의 이름은 토리예요.” | “오늘부터 방울이로 이름을 바꿨어요.” | 지금 이름은 방울이예요. 예전 이름과 바뀐 시점도 확인할 수 있어요. |

<a id="try"></a>
## 🪴 첫 기억을 심어 봐요

**🪟 Windows에서 시작하기**　[Go](https://go.dev/dl/)를 설치하고 소스 파일의 압축을 푼 뒤 [Try-Garden.cmd](Try-Garden.cmd)를 두 번 클릭하세요. 토마토 이름이 Pip에서 Poppy로 바뀝니다. 데이터베이스를 다시 열어 새 이름과 이전 이름을 확인하면 `Success!`가 표시돼요. 예시 데이터는 임시 폴더에만 저장되며 처음 빌드할 때는 인터넷 연결이 필요해요.

[go.mod](go.mod)에 명시된 버전 이상의 Go를 준비하고, 저장소 최상위 디렉터리에서 아래 블록 전체를 Bash에 붙여 넣으세요. 처음 빌드할 때는 Go 패키지를 내려받을 수 있어요. **API 키가 필요 없고, 서버를 실행하거나 기존 설정을 바꾸지도 않아요.**

```bash
(
  set -eu
  garden=$(mktemp -d)
  export PICOCLAW_HOME="$garden"
  export PICOCLAW_CONFIG="$PWD/config/memory.example.json"
  mkdir -p "$garden/workspace"
  CGO_ENABLED=0 go build -trimpath -tags goolm,stdjson -o "$garden/" ./cmd/picoclaw
  garden_memory() {
    "$garden/picoclaw" memory --workspace "$garden/workspace" --json "$@"
  }

  garden_memory add "창가에 둔 방울토마토의 이름은 토리예요." --subject plant.name --session day1
  garden_memory search "토리"
  garden_memory add "창가에 둔 방울토마토의 이름을 방울이로 바꿨어요." --subject plant.name --session day2
  garden_memory list --subject plant.name --status all
  garden_memory doctor
  printf '🌱 %s\n' "$garden"
)
```

**결과를 확인해 보세요** · 첫 검색에서는 토리가 나와요. 두 기록 모두 같은 주제인 `plant.name`으로 저장했기 때문에 마지막 목록에서 방울이는 `active`, 토리는 `superseded`로 표시돼요. `doctor`의 결과는 `{"ok":true}`예요. 명령을 실행할 때마다 프로그램이 새로 시작돼도 기록은 같은 로컬 SQLite 데이터베이스에 남아요.

이 예제에서는 무엇이 바뀌었는지 쉽게 확인할 수 있도록 기억을 직접 등록했어요. 마지막 줄에 표시되는 임시 폴더에 실행 파일과 실습 데이터가 들어 있어요. 체험이 끝나면 이 폴더를 지워도 돼요.

<a id="grow"></a>
## 🌷 평소 대화에도 적용해 봐요

PicoClaw v3의 `config.json` 최상위에 아래 `memory` 설정을 추가하세요. 기존 모델과 채널 설정은 그대로 두고 PicoClaw를 다시 시작하면 돼요. 나머지 항목은 [설정 예시](config/memory.example.json)에서 확인하세요.

```json
{
  "memory": {
    "enabled": true,
    "profile": "balanced",
    "allow_cloud": false,
    "emotional_memory": false
  }
}
```

| 프로필 | 추천 환경 | 데이터베이스 용량 상한 | 검색 1회당 최대 결과 수 |
| --- | --- | ---: | ---: |
| `lite` | 메모리가 적은 소형 기기 | 128 MiB | 4개 |
| `balanced` | 싱글 보드 컴퓨터, 데스크톱 | 512 MiB | 8개 |
| `full` | 서버 | 2,048 MiB | 16개 |

- **대화를 나누는 동안** 감각 정보는 잠깐만 RAM에 남고, 작업 기억은 해당 작업이 끝날 때까지 유지돼요. 최근 기억의 기본 범위는 7일이에요. 대화에 맞는 기록을 찾을 때 핵심 기억과 고정한 항목을 우선해요.
- **잠시 쉬는 동안** 하루와 일주일 단위로 일어난 일을 정리해요. “조언하기 전에 먼저 들어 줘” 같은 요청이 반복되면 앞으로의 대화 방식에 관한 제안이 검토 목록에 올라올 수 있어요.
- **다시 만날 때** SQLite 전문 검색과 BM25로 이야기의 실마리를 찾아요. 벡터 검색과 모델을 통한 정보 추출은 선택 사항이에요. 기본 자동 추출 규칙은 중국어 중심이라, 꼭 기억해야 할 한국어 정보는 CLI로 직접 등록하는 편이 좋아요.

<details>
<summary>🧺 자주 쓰는 명령 · <code>picoclaw memory</code> 뒤에 붙여 쓰세요</summary>

| 할 일 | 인수 |
| --- | --- |
| 설정과 기록 수 확인 | `status --json` |
| 검토할 제안 보기 | `list --status candidate` |
| 제안 승인 또는 거절 | `approve ID` / `reject ID` |
| 수정, 버전 확인, 수정 취소 | `update ID "새 내용"` · `versions ID` · `undo ID` |
| 이전할 내용 미리 보기 | `migrate --dry-run` |
| 기억 영구 삭제 | `forget ID` |

`ID`는 `list`에 표시된 값으로 바꿔 주세요. 이 명령들은 현재 설정된 작업 공간에 적용돼요. 예전 메모를 가져오기 전에 [이전 안내서](docs/migration/cognitive-memory.zh.md)를 읽어 보세요. 원본 파일은 그대로 남아요.

</details>

<a id="privacy"></a>
## 🍃 무엇을 남길지 직접 정하세요

대화 기능을 쓰려면 사용할 모델을 직접 설정하세요. OAuth로 로그인할 때만 OpenAI는 `PICOCLAW_OPENAI_OAUTH_CLIENT_ID`를, Antigravity는 `PICOCLAW_ANTIGRAVITY_OAUTH_CLIENT_ID`와 `PICOCLAW_ANTIGRAVITY_OAUTH_CLIENT_SECRET`을 설정하세요. 로컬 환경 변수로만 관리하고 Git에 올리지 마세요.

- 기억은 작업 공간, 에이전트, 사용자, 그룹별로 나눠 관리해요. 누가 말하는지 확인할 수 없으면 개인 기억을 불러오지 않아요. 감정 기억은 기본적으로 꺼져 있고 별도의 동의가 필요해요.
- `allow_cloud: false`는 기억 처리에 쓰이는 클라우드 서비스 이용을 제한해요. 대화 모델에는 선별한 기억의 일부가 프롬프트에 포함돼 전달돼요. 완전히 오프라인으로 쓰려면 대화 모델도 로컬에서 실행하고 도구와 채널의 외부 연결을 확인하세요.
- SQLite 데이터베이스는 작업 공간과 같은 상위 디렉터리의 `.picoclaw-memory`에 저장돼요. 파일 자체는 암호화되지 않으니 접근 권한을 제한하세요. 백업을 암호화할 때는 `export --encrypted`를 사용할 수 있어요.
- **삭제한 기억은 복구할 수 없어요.** 해당 기록과 버전 이력, 색인, 파생 요약, 출처를 정확히 확인할 수 있는 원래 대화 차례가 함께 삭제돼요. 예전 문서와 외부 서비스, 오프라인 백업에 남은 사본은 별도로 정리해 주세요.

<a id="tests"></a>
## 🔎 실험 노트

Ryzen 7 8845HS에서 `lite`의 데이터베이스 용량 상한을 512 MiB로 올리고 벡터가 없는 **합성 데이터 10만 건**으로 측정했어요. 검색 조건 4가지 중 가장 높은 P95는 **4.52 ms**였고, 자주 등장하는 단어로 관련 기억을 찾아 대화 문맥으로 구성하는 데 걸린 시간은 P95 기준 **4.97 ms**였어요. 모델의 답변 생성 시간은 제외했어요.

조정에 쓰지 않은 중국어 평가 질문 16개 중 **12개**에서 알맞은 기록을 첫 번째로 찾거나 해당하는 기록이 없다고 올바르게 판단했어요. 조정한 뒤 같은 질문으로 다시 측정한 결과는 **14개**였어요. 표현이 달라지면 기억을 놓치거나, 표를 어디에 뒀느냐는 질문에 보관 장소가 빠진 여행 기록을 가져올 수 있어요. [측정 방법과 실패 사례](pkg/memory/cognitive/RETRIEVAL.md)

```sh
go test -tags goolm,stdjson ./pkg/memory/... ./pkg/session ./cmd/picoclaw/internal/memory
go test -count=1 -v -run '^TestCognitiveRetrievalQuality$' ./pkg/memory/cognitive
```

[설계와 도입](docs/guides/cognitive-memory.zh.md) · [CLI 안내서](docs/guides/memory-cli.zh.md) · [SQLite 스키마](pkg/memory/cognitive/schema.sql) · [원본 README](README.upstream.md)

상세 안내서와 실험 보고서는 중국어로 작성돼 있어요.

---

[PicoClaw 기여자 여러분](https://github.com/sipeed/picoclaw)께 감사드립니다. 이 프로젝트는 기존 [MIT 라이선스](LICENSE)를 따릅니다. 기억을 잘못 불러오는 경우를 발견하셨나요? 가상의 이야기로 재현해 알려 주세요. 실제 대화는 내 정원에만 간직해요. 🌱
