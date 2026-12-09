-- The highlight groups of the built-in Git plugins of the Go side (the
-- marker plugins/git, and the backends plugins/gitstatus and
-- plugins/gitlog), as defaults to link. :help goda-filer-git-highlights
return {
  highlights = {
    GodaFilerGitModified = 'DiagnosticWarn',
    GodaFilerGitAdded = 'DiagnosticOk',
    GodaFilerGitStaged = 'DiagnosticOk',
    GodaFilerGitDeleted = 'DiagnosticError',
    GodaFilerGitConflict = 'DiagnosticError',
    GodaFilerGitUntracked = 'DiagnosticHint',
    GodaFilerGitIgnored = 'Comment',
    GodaFilerGitRefs = 'Special',
    GodaFilerGitDate = 'Number',
    GodaFilerGitHash = 'Identifier',
    GodaFilerGitScope = 'Type'
  }
}
