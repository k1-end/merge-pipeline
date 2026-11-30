@if($pages->hasPages())
<nav class="pagination" aria-label="Pagination">
    @if($pages->previousPageUrl())<a href="{{ $pages->previousPageUrl() }}">Previous</a>@endif
    <span>Page {{ $pages->currentPage() }} of {{ $pages->lastPage() }}</span>
    @if($pages->nextPageUrl())<a href="{{ $pages->nextPageUrl() }}">Next</a>@endif
</nav>
@endif
