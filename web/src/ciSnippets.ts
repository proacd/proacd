/** What to add to a CI so that it tells the hub about each new image. The tag must be the one the image was pushed with. */
export const ciSnippets = (url: string) => [
  {
    id: 'github',
    label: 'GitHub Actions',
    file: '.github/workflows/*.yml',
    code: `# After the step that pushes the image, in the same job.
# The tag must be the one the image was pushed with.
- name: Tell ProaCD about the new version
  env:
    PROACD_TOKEN: \${{ secrets.PROACD_TOKEN }}
  run: |
    curl -fsS --retry 3 -X POST "${url}" \\
      -H "Authorization: Bearer $PROACD_TOKEN" \\
      -H "Content-Type: application/json" \\
      -d "{\\"tag\\":\\"\${GITHUB_SHA::8}\\",\\"commit\\":\\"$GITHUB_SHA\\"}"
`,
  },
  {
    id: 'gitlab',
    label: 'GitLab CI',
    file: '.gitlab-ci.yml',
    code: `# In a stage that runs after the one that pushes the image.
# The tag must be the one the image was pushed with.
proacd:
  stage: deploy
  image: curlimages/curl:latest
  resource_group: proacd   # an older pipeline never announces after a newer one
  rules:
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
  script:
    - >
      curl -fsS --retry 3 -X POST "${url}"
      -H "Authorization: Bearer $PROACD_TOKEN"
      -H "Content-Type: application/json"
      -d "{\\"tag\\":\\"$CI_COMMIT_SHORT_SHA\\",\\"commit\\":\\"$CI_COMMIT_SHA\\"}"
`,
  },
]
